package server

import (
	"context"
	"errors"
	"net/http"
	"time"

	"capybara/internal/openwrt"
	"capybara/internal/rulesync"
	"capybara/internal/tasks"
)

const (
	taskBackupPath  = tasksPath + "/backup"
	taskRemotePath  = tasksPath + "/remote"
	taskRestorePath = tasksPath + "/restore"
)

// 远程列表含脚本正文. 读取和确认都需要已登录的同源 POST, 并沿用配置写入的重启保护.
func (a *api) taskRemote(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if !a.authorizeDAV(w, r) {
		return
	}
	var id, revision, zone string
	restore := r.URL.Path == taskRestorePath
	fields := map[string]any{}
	if restore {
		fields = map[string]any{"id": &id, "revision": &revision, "timezone": &zone}
	}
	if !readObject(w, r, 1024, fields) {
		return
	}
	if restore && (!tasks.ValidID(id) || !openwrt.ValidRevision(revision) || zone == "") {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	finish := a.beginActivity(w, sharedChange)
	if finish == nil {
		davError(w, rulesync.ErrBusy)
		return
	}
	defer finish()
	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()
	var err error
	if restore {
		err = a.dav.RestoreTask(ctx, id, revision, zone)
		if err == nil {
			writeJSON(w, map[string]string{"id": id})
		}
	} else {
		var rows []rulesync.RemoteTask
		rows, err = a.dav.RemoteTasks(ctx)
		if err == nil {
			writeJSON(w, map[string]any{"tasks": rows})
		}
	}
	if errors.Is(err, openwrt.ErrTaskPending) || a.tasksBlocked.Load() {
		a.scheduleRecovery(recoverTasks)
	}
	if err != nil {
		taskRemoteError(w, err)
	}
}

func taskRemoteError(w http.ResponseWriter, err error) {
	code := 0
	var message string
	switch {
	case errors.Is(err, rulesync.ErrChanged):
		code, message = http.StatusPreconditionFailed, "远程任务, 本机任务或时区已变化, 请重新核对"
	case errors.Is(err, openwrt.ErrCronMissing):
		code, message = http.StatusFailedDependency, "请检查本机脚本解释器或预置动作所需的命令"
	case errors.Is(err, openwrt.ErrTaskPending):
		code, message = http.StatusConflict, "定时任务正在恢复, 请稍后重试"
	default:
		davError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	writeJSON(w, map[string]string{"error": message})
}
