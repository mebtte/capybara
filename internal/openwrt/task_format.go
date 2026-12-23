package openwrt

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"capybara/internal/tasks"
)

const (
	taskBegin   = "# BEGIN capybara-task-v1 "
	taskEnd     = "# END capybara-task-v1 "
	taskCommand = "/usr/bin/capybara run-task scheduled "
	taskHeader  = "# capybara-task-v1 "
)

// 首行注释保存任务定义. 内置动作只含这一行, 脚本任务的正文与首行共同确定版本.
func taskScript(d tasks.Definition) (body, revision string) {
	code := d.Code
	d.Code = ""
	header, _ := json.Marshal(d)
	body = taskHeader + string(header) + "\n" + code
	return body, fmt.Sprintf("%x", sha256.Sum256([]byte(body)))
}

func scriptPath(dir, id, revision string) string {
	return filepath.Join(dir, "task-"+id+"-"+revision+".script")
}

func readTask(dir, id, revision string) (tasks.Task, error) {
	t := tasks.Task{ID: id, Revision: revision}
	if !tasks.ValidID(id) || !tasks.ValidRevision(revision) {
		return t, ErrCronConflict
	}
	_, err := readManagedFile(scriptPath(dir, id, revision), inspectPrivateRecord, 128<<10, func(data []byte) bool {
		header, code, ok := bytes.Cut(data, []byte("\n"))
		if !ok || !bytes.HasPrefix(header, []byte(taskHeader)) ||
			json.Unmarshal(header[len(taskHeader):], &t.Definition) != nil {
			return false
		}
		t.Code = string(code)
		body, hash := taskScript(t.Definition)
		return hash == revision && string(data) == body && t.Plans != nil && t.Validate() == nil
	})
	if errors.Is(err, os.ErrInvalid) || errors.Is(err, syscall.ELOOP) || errors.Is(err, os.ErrPermission) || errors.Is(err, os.ErrNotExist) {
		return t, errors.Join(ErrCronConflict, err)
	}
	return t, err
}

type taskEntry struct {
	tasks.Task
	start, end int
}

func taskBlock(t tasks.Task) string {
	var b strings.Builder
	fmt.Fprintln(&b, taskBegin+t.ID, t.Revision)
	// 仅插入解析器生成的时间字段和固定格式的 ID. 后台派发让 crond 在下次命中时仍能登记跳过记录.
	exprs, _ := tasks.Expressions(t.Plans)
	for _, expr := range exprs {
		fmt.Fprintln(&b, expr, taskCommand+t.ID, t.Revision, ">/dev/null 2>&1 &")
	}
	fmt.Fprintln(&b, taskEnd+t.ID)
	return b.String()
}

func scheduledTask(t tasks.Task) bool {
	for _, p := range t.Plans {
		if p.Enabled {
			return true
		}
	}
	return false
}

func taskEntries(dir, body, only string) ([]taskEntry, error) {
	var entries []taskEntry
	err := walkTaskEntries(dir, body, only, func(e taskEntry) error {
		// 列表和历史只需元数据, 在读取下一条前释放脚本正文.
		if only == "" {
			e.Code = ""
		}
		entries = append(entries, e)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return entries, nil
}

// 以完整受管段为唯一生效指针. 只读取本次操作选中的脚本, 保留其余行及管理员的排版.
func walkTaskEntries(dir, body, only string, visit func(taskEntry) error) error {
	seen := map[string]bool{}
	offset, end := 0, 0
	for raw := range strings.SplitAfterSeq(body, "\n") {
		pos := offset
		offset += len(raw)
		line := strings.TrimSpace(raw)
		if only != "" && !strings.Contains(line, only) {
			continue
		}
		switch {
		case strings.HasPrefix(line, taskBegin):
			id, rev, _ := strings.Cut(strings.TrimPrefix(line, taskBegin), " ")
			if seen[id] || only != "" && id != only {
				return ErrCronConflict
			}
			t, err := readTask(dir, id, rev)
			if err != nil {
				return err
			}
			block := taskBlock(t)
			if !strings.HasPrefix(body[pos:], block) {
				return ErrCronConflict
			}
			end = pos + len(block)
			if err := visit(taskEntry{t, pos, end}); err != nil {
				return err
			}
			seen[id] = true
		case strings.HasPrefix(line, "# BEGIN capybara-task"), strings.HasPrefix(line, "# END capybara-task"), strings.Contains(line, taskCommand):
			if pos >= end {
				return ErrCronConflict
			}
		}
	}
	return nil
}

func currentTask(dir, body, id string) (taskEntry, error) {
	entries, err := taskEntries(dir, body, id)
	if err != nil || len(entries) == 0 {
		return taskEntry{}, err
	}
	return entries[0], nil
}

func (e taskEntry) replace(body, block string) string {
	if e.ID != "" {
		return body[:e.start] + block + body[e.end:]
	}
	if body != "" && !strings.HasSuffix(body, "\n") {
		body += "\n"
	}
	return body + block
}
