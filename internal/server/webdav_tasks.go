package server

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"time"

	"capybara/internal/openwrt"
	"capybara/internal/rulesync"
	"capybara/internal/webdav"
)

type syncTasks struct {
	mu       sync.Mutex
	stopping bool
	wg       sync.WaitGroup
	workers  [webdav.ResourceCount]syncWorker
}

type syncWorker struct {
	active, dirty bool
}

func (t *syncTasks) running(resource webdav.Resource) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.workers[resource].active
}

func (t *syncTasks) stop() {
	t.mu.Lock()
	t.stopping = true
	t.mu.Unlock()
	t.wg.Wait()
}

func (a *api) recoverSync(ctx context.Context, startup bool) bool {
	if a.dav == nil {
		return false
	}
	recover := a.dav.Recover
	if startup {
		recover = a.dav.RecoverOnStart
	}
	err := recover(ctx)
	if errors.Is(err, openwrt.ErrTaskPending) {
		a.scheduleRecovery(recoverTasks)
	}
	blocked := errors.Is(err, openwrt.ErrCronConflict) || errors.Is(err, rulesync.ErrStorage)
	a.davBlocked.Store(blocked)
	return err != nil && !blocked
}

func (a *api) startSync(w http.ResponseWriter, r *http.Request, resource webdav.Resource, cmd rulesync.Command) error {
	t := &a.davTasks
	t.mu.Lock()
	if t.stopping || t.workers[resource].active {
		t.mu.Unlock()
		return rulesync.ErrBusy
	}
	finish := a.beginActivity(w, sharedChange)
	if finish == nil {
		t.mu.Unlock()
		return rulesync.ErrBusy
	}
	t.wg.Add(1)
	t.workers[resource].active = true
	t.mu.Unlock()
	work, err := a.dav.Job(resource).Start(r.Context(), cmd)
	if errors.Is(err, openwrt.ErrRuleSyncPending) || a.davBlocked.Load() {
		a.scheduleRecovery(recoverSync)
	}
	if work == nil {
		t.mu.Lock()
		repeat := t.workers[resource].dirty
		t.workers[resource] = syncWorker{}
		t.mu.Unlock()
		finish()
		if repeat {
			a.syncResource(r.Context(), resource)
		}
		t.wg.Done()
		return err
	}
	go a.runSync(context.WithoutCancel(r.Context()), resource, work, finish)
	return nil
}

// 网络请求不占用代理或 DHCP 写锁. 请求在途时有新编辑, 当前轮完成后再读取一次最新配置.
func (a *api) syncAfterSave(ctx context.Context, hosts bool) {
	if hosts {
		a.syncResource(ctx, webdav.Hosts)
	} else {
		a.syncResource(ctx, webdav.ProxyRules)
	}
}
func (a *api) syncResource(ctx context.Context, resource webdav.Resource) {
	if a.dav == nil || !a.dav.Job(resource).Enabled() {
		return
	}
	t := &a.davTasks
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.stopping {
		return
	}
	worker := &t.workers[resource]
	if worker.active {
		worker.dirty = true
		return
	}
	finish := a.beginActivity(nil, sharedChange)
	if finish == nil {
		return
	}
	t.wg.Add(1)
	worker.active = true
	go a.runSync(context.WithoutCancel(ctx), resource, nil, finish)
}

func (a *api) runSync(ctx context.Context, resource webdav.Resource, work func(context.Context) error, finish func()) {
	t := &a.davTasks
	defer t.wg.Done()
	defer finish()
	for {
		run, cancel := context.WithTimeout(ctx, 2*time.Minute)
		var err error
		if work != nil {
			err = work(run)
			work = nil
		} else {
			// 定时执行器可能正在等待远端响应. 将此时发生的本地编辑留到它释放文件锁后上传.
			for {
				err = a.dav.Job(resource).Auto(run)
				if !errors.Is(err, rulesync.ErrBusy) || run.Err() != nil {
					break
				}
				time.Sleep(250 * time.Millisecond)
			}
		}
		cancel()
		if resource == webdav.Tasks && errors.Is(err, openwrt.ErrTaskPending) {
			a.scheduleRecovery(recoverTasks)
		}
		if resource == webdav.Subscriptions && err == nil {
			a.startPendingDNS(ctx)
		}
		if resource == webdav.ProxyRules || resource == webdav.ProxyOutlets {
			a.proxyResult(err)
		}
		if a.dns != nil && a.dns.Pending() {
			a.scheduleRecovery(recoverDNS)
		}
		if err != nil && !errors.Is(err, rulesync.ErrBusy) {
			a.scheduleRecovery(recoverSync)
		}
		t.mu.Lock()
		worker := &t.workers[resource]
		repeat := worker.dirty && !t.stopping
		*worker = syncWorker{active: repeat}
		t.mu.Unlock()
		if !repeat {
			return
		}
	}
}
