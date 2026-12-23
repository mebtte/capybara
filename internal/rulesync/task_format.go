package rulesync

import (
	"encoding/json"
	"errors"
	"regexp"
	"unicode/utf8"

	"capybara/internal/tasks"
)

var (
	errTaskFormat = errors.New("WebDAV 任务备份格式错误, 请检查 tasks.json 的版本和任务内容")
	actionName    = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,63}$`)
)

// 备份只包含可移植的任务定义. 计划的启用状态只存在于本机.
type backupPlan struct {
	Kind string `json:"kind"`
	Cron string `json:"cron"`
}

type backupTask struct {
	ID          string       `json:"id"`
	Name        string       `json:"name"`
	Action      string       `json:"action,omitempty"`
	Code        string       `json:"code,omitempty"`
	Interpreter string       `json:"interpreter,omitempty"`
	Timeout     int          `json:"timeout,omitempty"`
	Plans       []backupPlan `json:"plans"`
}

type taskDocument struct {
	Version int          `json:"version"`
	Tasks   []backupTask `json:"tasks"`
}

func exportTask(t tasks.Task) backupTask {
	row := backupTask{
		ID: t.ID, Name: t.Name, Action: t.Action, Code: t.Code, Interpreter: t.Interpreter,
		Timeout: t.Timeout, Plans: make([]backupPlan, len(t.Plans)),
	}
	for i, p := range t.Plans {
		row.Plans[i] = backupPlan{p.Kind, p.Cron}
	}
	return row
}

func (row backupTask) definition() tasks.Definition {
	d := tasks.Definition{
		Name: row.Name, Action: row.Action, Code: row.Code, Interpreter: row.Interpreter,
		Timeout: row.Timeout, Plans: make([]tasks.Plan, len(row.Plans)),
	}
	for i, p := range row.Plans {
		d.Plans[i] = tasks.Plan{Kind: p.Kind, Cron: p.Cron}
	}
	return d
}

func (p *backupPlan) UnmarshalJSON(data []byte) error {
	if !fields(data, map[string]any{"kind": &p.Kind, "cron": &p.Cron}) {
		return errTaskFormat
	}
	return nil
}

// 区分两种互斥的字段集合. 保留新版预置动作供展示, 具体动作在恢复时由本机确认支持.
func (row *backupTask) UnmarshalJSON(data []byte) error {
	var header struct {
		Action json.RawMessage `json:"action"`
	}
	if json.Unmarshal(data, &header) != nil {
		return errTaskFormat
	}
	keys := map[string]any{"id": &row.ID, "name": &row.Name, "plans": &row.Plans}
	if header.Action != nil {
		keys["action"] = &row.Action
	} else {
		keys["code"], keys["interpreter"], keys["timeout"] = &row.Code, &row.Interpreter, &row.Timeout
	}
	if !fields(data, keys) || !tasks.ValidID(row.ID) || row.Plans == nil || len(row.Plans) > 32 {
		return errTaskFormat
	}
	d := row.definition()
	if header.Action != nil {
		if !actionName.MatchString(row.Action) || !tasks.ValidName(d.Name) {
			return errTaskFormat
		}
		if _, err := tasks.Expressions(d.Plans); err != nil {
			return errTaskFormat
		}
		return nil
	}
	if d.Validate() != nil {
		return errTaskFormat
	}
	return nil
}

func decodeBackup(data []byte) ([]backupTask, error) {
	var doc taskDocument
	if !utf8.Valid(data) || !fields(data, map[string]any{"version": &doc.Version, "tasks": &doc.Tasks}) || doc.Version != formatVersion || doc.Tasks == nil {
		return nil, errTaskFormat
	}
	seen := make(map[string]bool, len(doc.Tasks))
	for _, row := range doc.Tasks {
		if seen[row.ID] {
			return nil, errTaskFormat
		}
		seen[row.ID] = true
	}
	return doc.Tasks, nil
}
