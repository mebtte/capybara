package openwrt

import (
	"context"
	"errors"
	"syscall"
	"time"

	"capybara/internal/tasks"
)

type TaskInfo struct {
	tasks.Task
	Next          []int64    `json:"next"`
	Last          *tasks.Run `json:"last"`
	Timezone      string     `json:"timezone,omitempty"`
	MissingAction bool       `json:"missingAction,omitempty"`
}

type TaskIndex struct {
	Time         int64      `json:"time"`
	Timezone     string     `json:"timezone"`
	Interpreters []string   `json:"interpreters"`
	Tasks        []TaskInfo `json:"tasks"`
	CronIssue    string     `json:"cronIssue,omitempty"`
}

// 列表只返回摘要. 详情和预览共用路由器当前时区, 便于保存前核对.
func (m *TaskManager) Index(ctx context.Context, id string) (TaskIndex, error) {
	var index TaskIndex
	unlock, err := lockCron(ctx)
	if err != nil {
		return index, err
	}
	defer unlock()
	h, release, err := m.acquire(ctx, syscall.LOCK_SH)
	if err != nil {
		return index, err
	}
	defer release()
	file, err := readCronFile(m.path)
	if err != nil {
		return index, err
	}
	entries, err := taskEntries(h.Dir, file.body, id)
	if err != nil {
		return index, err
	}
	if id != "" && len(entries) == 0 {
		return index, ErrTaskNotFound
	}
	now, zone, err := m.clock(ctx)
	if err != nil {
		return index, err
	}
	index = TaskIndex{Time: now.Unix(), Timezone: zone, Interpreters: m.interpreters(), Tasks: []TaskInfo{}}
	last, err := h.LatestAll()
	if err != nil {
		return index, err
	}
	enabled := false
	for _, e := range entries {
		next, err := tasks.Preview(e.Plans, now)
		if err != nil {
			return index, err
		}
		info := TaskInfo{Task: e.Task, Next: next, Last: last[e.ID], MissingAction: !m.actionAvailable(e.Action)}
		if id == "" {
			info.Code = ""
		} else {
			info.Timezone = zone
		}
		index.Tasks = append(index.Tasks, info)
		enabled = enabled || scheduledTask(e.Task)
	}
	if enabled && id == "" {
		state, err := m.state(ctx, "/usr/bin/capybara")
		switch {
		case errors.Is(err, ErrCronMissing):
			index.CronIssue = "missing"
		case err != nil:
			return index, err
		case !state.enabled || !state.running:
			index.CronIssue = "stopped"
		}
	}
	return index, nil
}

func (m *TaskManager) Clock(ctx context.Context) (time.Time, string, error) { return m.clock(ctx) }

type TaskHistoryQuery struct {
	ID     string
	RunID  int64
	Before int64
	Limit  int
}

// 正在清理的已删除任务立即隐藏. 单条输出也同时匹配任务 ID 和记录 ID.
func (m *TaskManager) History(ctx context.Context, query TaskHistoryQuery) (any, error) {
	h, release, err := m.acquire(ctx, syscall.LOCK_SH)
	if err != nil {
		return nil, err
	}
	defer release()
	if query.ID != "" {
		e, err := m.readEntry(h.Dir, query.ID)
		if err != nil {
			return nil, err
		}
		if e.ID == "" {
			return nil, ErrTaskNotFound
		}
		if query.RunID > 0 {
			output, err := h.Output(query.ID, query.RunID)
			return map[string]string{"output": output}, err
		}
		return h.ListBefore(query.ID, query.Before, query.Limit)
	}
	runs, err := h.List("")
	if err != nil {
		return nil, err
	}
	file, err := readCronFile(m.path)
	if err != nil {
		return nil, err
	}
	entries, err := taskEntries(h.Dir, file.body, "")
	if err != nil {
		return nil, err
	}
	visible := map[string]bool{}
	for _, e := range entries {
		visible[e.ID] = true
	}
	result := runs[:0]
	for _, run := range runs {
		if visible[run.TaskID] {
			result = append(result, run)
		}
	}
	return result, nil
}
