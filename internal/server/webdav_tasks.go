package server

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"time"

	"capybara/internal/openwrt"
	"capybara/internal/rulesync"
)

type syncTasks struct {
	mu           sync.Mutex
	stopping     bool
	wg           sync.WaitGroup
	rules, hosts syncWorker
}

type syncWorker struct {
	active, dirty bool
}

func (t *syncTasks) worker(hosts bool) *syncWorker {
	if hosts {
		return &t.hosts
	}
	return &t.rules
}

func (t *syncTasks) running(hosts bool) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.worker(hosts).active
}

func (t *syncTasks) stop() {
	t.mu.Lock()
	t.stopping = true
	t.mu.Unlock()
	t.wg.Wait()
}

func (a *api) recoverSync(ctx context.Context) bool {
	if a.dav == nil {
		return false
	}
	err := a.dav.Recover(ctx)
	blocked := errors.Is(err, openwrt.ErrCronConflict) || errors.Is(err, rulesync.ErrStorage)
	a.davBlocked.Store(blocked)
	return err != nil && !blocked
}

func (a *api) startSync(w http.ResponseWriter, r *http.Request, hosts bool, cmd rulesync.Command) error {
	t := &a.davTasks
	t.mu.Lock()
	if t.stopping || t.worker(hosts).active {
		t.mu.Unlock()
		return rulesync.ErrBusy
	}
	finish := a.beginActivity(w, sharedChange)
	if finish == nil {
		t.mu.Unlock()
		return rulesync.ErrBusy
	}
	t.wg.Add(1)
	t.worker(hosts).active = true
	t.mu.Unlock()
	work, err := a.dav.For(hosts).Start(r.Context(), cmd)
	if errors.Is(err, openwrt.ErrRuleSyncPending) || a.davBlocked.Load() {
		a.scheduleRecovery(recoverSync)
	}
	if work == nil {
		t.mu.Lock()
		repeat := t.worker(hosts).dirty
		*t.worker(hosts) = syncWorker{}
		t.mu.Unlock()
		finish()
		if repeat {
			a.syncAfterSave(r.Context(), hosts)
		}
		t.wg.Done()
		return err
	}
	go a.runSync(context.WithoutCancel(r.Context()), hosts, work, finish)
	return nil
}

// 网络请求不占用代理或 DHCP 写锁. 请求在途时有新编辑, 当前轮完成后再读取一次最新配置.
func (a *api) syncAfterSave(ctx context.Context, hosts bool) {
	if a.dav == nil || !a.dav.For(hosts).Enabled() {
		return
	}
	t := &a.davTasks
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.stopping {
		return
	}
	worker := t.worker(hosts)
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
	go a.runSync(context.WithoutCancel(ctx), hosts, nil, finish)
}

func (a *api) runSync(ctx context.Context, hosts bool, work func(context.Context) error, finish func()) {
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
			// 整点执行器可能正在等待远端响应. 将此时发生的本地编辑留到它释放文件锁后上传.
			for {
				err = a.dav.For(hosts).Auto(run)
				if !errors.Is(err, rulesync.ErrBusy) || run.Err() != nil {
					break
				}
				time.Sleep(250 * time.Millisecond)
			}
		}
		cancel()
		if !hosts {
			a.proxyResult(err)
		}
		if err != nil && !errors.Is(err, rulesync.ErrBusy) {
			a.scheduleRecovery(recoverSync)
		}
		t.mu.Lock()
		worker := t.worker(hosts)
		repeat := worker.dirty && !t.stopping
		*worker = syncWorker{active: repeat}
		t.mu.Unlock()
		if !repeat {
			return
		}
	}
}
