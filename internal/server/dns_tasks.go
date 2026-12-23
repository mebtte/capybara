package server

import (
	"context"
	"errors"
	"sync"
	"time"

	"capybara/internal/dnsconfig"
)

type dnsTask struct {
	sync.Mutex
	active, all, stopping, repeat bool
	id, message                   string
	cancel                        context.CancelFunc
	wg                            sync.WaitGroup
}

func (t *dnsTask) stop() {
	t.Lock()
	t.stopping = true
	if t.cancel != nil {
		t.cancel()
	}
	t.Unlock()
	t.wg.Wait()
}

func (a *api) startPendingDNS(ctx context.Context) {
	if a.dns != nil {
		_ = a.startDNS(ctx, "", "")
	}
}

// 下载进程锁由启动请求交给后台任务. 同步或编辑在下载期间写入的新订阅在下一轮刷新.
func (a *api) startDNS(ctx context.Context, revision, id string) error {
	t := &a.dnsTask
	t.Lock()
	defer t.Unlock()
	if t.active || t.stopping {
		if revision == "" {
			t.repeat = true
		}
		return dnsconfig.ErrBusy
	}
	finish := a.beginActivity(nil, sharedChange)
	if finish == nil {
		return dnsconfig.ErrBusy
	}
	work, err := a.dns.Start(ctx, revision, id, false)
	if err != nil || work == nil {
		finish()
		return err
	}
	t.message, t.id, t.all, t.active = "", id, revision != "" && id == "", true
	run, cancel := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Minute)
	t.cancel = cancel
	t.wg.Add(1)
	go func() {
		defer t.wg.Done()
		defer finish()
		defer cancel()
		err := work(run)
		if a.dns.Pending() {
			a.scheduleRecovery(recoverDNS)
		}
		t.Lock()
		again := t.repeat && !t.stopping
		t.active, t.repeat, t.cancel = false, false, nil
		if err != nil && !errors.Is(err, dnsconfig.ErrChanged) {
			t.message = "更新订阅失败, 请核对服务状态并重试"
		}
		t.Unlock()
		if again {
			a.startPendingDNS(ctx)
		}
	}()
	return nil
}
