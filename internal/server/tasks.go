package server

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"capybara/internal/openwrt"
	"capybara/internal/tasks"
	"capybara/internal/webdav"
)

const tasksPath = sessionPath + "/tasks"

type taskManager interface {
	Index(context.Context, string) (openwrt.TaskIndex, error)
	Clock(context.Context) (time.Time, string, error)
	Change(context.Context, openwrt.TaskChange) (string, error)
	Start(context.Context, string, string) (tasks.Run, error)
	RebootTask(context.Context, string, string, func() error) error
	History(context.Context, openwrt.TaskHistoryQuery) (any, error)
	Recover(context.Context) error
}

type taskPlans []tasks.Plan

// 区分显式空数组、遗漏开关和无效计划, 避免保存时意外启停任务.
func (plans *taskPlans) UnmarshalJSON(data []byte) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	if start, err := dec.Token(); err != nil || start != json.Delim('[') {
		return openwrt.ErrTaskInvalid
	}
	*plans = taskPlans{}
	for dec.More() {
		var p tasks.Plan
		var enabled *bool
		if len(*plans) >= 32 || !decodeFields(dec, map[string]any{"kind": &p.Kind, "cron": &p.Cron, "enabled": &enabled}) || enabled == nil {
			return openwrt.ErrTaskInvalid
		}
		p.Enabled = *enabled
		*plans = append(*plans, p)
	}
	if end, err := dec.Token(); err != nil || end != json.Delim(']') {
		return openwrt.ErrTaskInvalid
	}
	return nil
}

func (a *api) taskRequest(w http.ResponseWriter, r *http.Request) {
	action := strings.TrimPrefix(r.URL.Path, tasksPath)
	method := http.MethodPost
	if action == "" {
		method = http.MethodGet
	}
	if r.Method != method {
		w.Header().Set("Allow", method)
		w.WriteHeader(405)
		return
	}
	if !a.authorizeUpdate(w, r) {
		return
	}
	m := a.runtime.Tasks
	if m == nil {
		w.WriteHeader(503)
		return
	}
	ctx := r.Context()
	var result any
	var err error
	switch action {
	case "":
		result, err = m.Index(ctx, "")
	case "/preview":
		var plans taskPlans
		if !readObject(w, r, 32<<10, map[string]any{"plans": &plans}) {
			return
		}
		now, zone, clockErr := m.Clock(ctx)
		if clockErr != nil {
			failure(w, clockErr)
			return
		}
		next, problem := tasks.Preview(plans, now)
		if problem != nil {
			// 解析器只返回计划序号、字段名和允许的范围.
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": problem.Error()})
			return
		}
		result = map[string]any{"time": now.Unix(), "timezone": zone, "next": next}
	case "/detail":
		id, ok := readField(w, r, "id", 256)
		if !ok {
			return
		}
		if !tasks.ValidID(id) {
			w.WriteHeader(400)
			return
		}
		var index openwrt.TaskIndex
		index, err = m.Index(ctx, id)
		if err == nil && len(index.Tasks) == 1 {
			result = index.Tasks[0]
		} else if err == nil {
			err = openwrt.ErrTaskNotFound
		}
	case "/history", "/output":
		query, ok := readTaskHistory(w, r, action)
		if !ok {
			return
		}
		result, err = m.History(ctx, query)
	case "/save", "/delete", "/run", "/repair", "/reboot":
		a.taskWrite(w, r, action)
		return
	default:
		w.WriteHeader(http.StatusNotFound)
		return
	}
	if err != nil {
		taskError(w, err)
		return
	}
	writeJSON(w, result)
}

func readTaskHistory(w http.ResponseWriter, r *http.Request, action string) (openwrt.TaskHistoryQuery, bool) {
	var q openwrt.TaskHistoryQuery
	var id *string
	var before *int64
	var limit *int
	fields := map[string]any{"id": &id}
	if action == "/output" {
		fields["runId"] = &q.RunID
	} else {
		fields["before"] = &optionalField{&before}
		fields["limit"] = &optionalField{&limit}
	}
	if !readObject(w, r, 256, fields) {
		return q, false
	}
	// 空 ID 只用于任务首页的固定汇总. 单任务按运行编号翻页, 新增记录时仍能接续上一页.
	if action == "/history" && id != nil && *id == "" && before == nil && limit == nil {
		return q, true
	}
	if id == nil || !tasks.ValidID(*id) || action == "/output" && q.RunID <= 0 ||
		before != nil && *before <= 0 || limit != nil && (*limit <= 0 || *limit > tasks.MaxHistoryLimit) {
		w.WriteHeader(http.StatusBadRequest)
		return q, false
	}
	q.ID = *id
	if before != nil {
		q.Before = *before
	}
	if action == "/history" {
		q.Limit = tasks.MaxHistoryLimit
		if limit != nil {
			q.Limit = *limit
		}
	}
	return q, true
}

type taskInput struct {
	openwrt.TaskChange
	backupRevision string
}

func readTaskChange(w http.ResponseWriter, r *http.Request, action string) (*taskInput, bool) {
	var id, rev *string
	var preset, code, interpreter *string
	var timeout *int
	var change taskInput
	var d tasks.Definition
	fields := map[string]any{"id": &id, "revision": &rev}
	limit := int64(256)
	if action == "/delete" {
		fields["backupRevision"] = &optionalField{&change.backupRevision}
	}
	if action == "/save" {
		limit = 512 << 10
		fields["timezone"] = &change.Timezone
		fields["name"], fields["action"] = &d.Name, &optionalField{&preset}
		fields["code"] = &optionalField{&code}
		fields["interpreter"], fields["timeout"] = &optionalField{&interpreter}, &optionalField{&timeout}
		fields["plans"] = (*taskPlans)(&d.Plans)
		change.Definition = &d
	}
	if !readObject(w, r, limit, fields) {
		return nil, false
	}
	if id == nil || rev == nil || change.backupRevision != "" && !openwrt.ValidRevision(change.backupRevision) {
		w.WriteHeader(400)
		return nil, false
	}
	creating := action == "/save" && *id == "" && *rev == ""
	if !creating && (!tasks.ValidID(*id) || !tasks.ValidRevision(*rev)) {
		w.WriteHeader(400)
		return nil, false
	}
	if action == "/save" {
		// 预设和脚本各自有一组完整的运行参数. 显式空值也要按提交的类型核对.
		switch {
		case preset != nil && code == nil && interpreter == nil && timeout == nil:
			d.Action = *preset
		case preset == nil && code != nil && interpreter != nil && timeout != nil:
			d.Code, d.Interpreter, d.Timeout = *code, *interpreter, *timeout
		default:
			w.WriteHeader(400)
			return nil, false
		}
		if d.Validate() != nil || change.Timezone == "" {
			w.WriteHeader(400)
			return nil, false
		}
	}
	change.ID, change.Revision, change.Repair = *id, *rev, action == "/repair"
	return &change, true
}

func (a *api) taskWrite(w http.ResponseWriter, r *http.Request, action string) {
	change, ok := readTaskChange(w, r, action)
	if !ok {
		return
	}
	if action == "/reboot" {
		a.confirmReboot(w, r, change.ID, change.Revision)
		return
	}
	finish := a.beginActivity(w, sharedChange)
	if finish == nil {
		w.WriteHeader(503)
		return
	}
	defer finish()
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(45 * time.Second))
	ctx, cancel := context.WithTimeout(r.Context(), 40*time.Second)
	defer cancel()
	var result any
	var err error
	if action == "/run" {
		result, err = a.runtime.Tasks.Start(ctx, change.ID, change.Revision)
	} else if action == "/delete" && a.dav != nil {
		err = a.dav.DeleteTask(ctx, change.ID, change.Revision, change.backupRevision)
	} else {
		var saved string
		saved, err = a.runtime.Tasks.Change(ctx, change.TaskChange)
		if action == "/save" {
			result = map[string]string{"id": saved}
		}
	}
	if errors.Is(err, openwrt.ErrTaskPending) || a.tasksBlocked.Load() {
		a.scheduleRecovery(recoverTasks)
	}
	if err != nil {
		taskError(w, err)
		return
	}
	if action == "/save" || action == "/delete" {
		a.syncResource(ctx, webdav.Tasks)
	}
	if result == nil {
		w.WriteHeader(204)
		return
	}
	writeJSON(w, result)
}

func taskError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, openwrt.ErrTaskInvalid):
		w.WriteHeader(400)
	case errors.Is(err, openwrt.ErrTaskChanged):
		w.WriteHeader(412)
	case errors.Is(err, tasks.ErrBusy):
		w.WriteHeader(423)
	case errors.Is(err, openwrt.ErrTaskNotFound), errors.Is(err, sql.ErrNoRows):
		w.WriteHeader(404)
	case errors.Is(err, openwrt.ErrCronConflict):
		w.WriteHeader(http.StatusConflict)
	case errors.Is(err, openwrt.ErrCronMissing):
		w.WriteHeader(http.StatusFailedDependency)
	case errors.Is(err, openwrt.ErrCronRollback):
		w.WriteHeader(http.StatusInternalServerError)
	default:
		failure(w, err)
	}
}
