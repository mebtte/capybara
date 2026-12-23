package meter

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

type watcher struct {
	plan
	root, dir string
	info      os.FileInfo
	selected  map[string]selection
	pending   map[string]bool
	nextCheck time.Time
}

// 在独立转发器中跟随内核选路. 与 DHCP, 防火墙和服务重载共用网络锁,
// 配置更新优先执行, 已应用的计数表和转发始终由系统独立运行.
func Watch(ctx context.Context, root, dir string) {
	w := watcher{root: root, dir: dir}
	for ctx.Err() == nil {
		delay := w.step(ctx)
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
	}
}

func (w *watcher) step(parent context.Context) time.Duration {
	lock, err := os.OpenFile(filepath.Join(w.dir, "lock"), os.O_RDWR|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return time.Second
	}
	defer lock.Close()
	if syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		return 250 * time.Millisecond
	}
	if _, err = os.Stat(filepath.Join(w.dir, "applied")); err != nil {
		return time.Second
	}
	path := filepath.Join(w.dir, "meter.ready")
	info, err := os.Stat(path)
	if err != nil {
		return 2 * time.Second
	}
	if !same(w.info, info) {
		var p plan
		b, err := os.ReadFile(path)
		if err != nil || json.Unmarshal(b, &p) != nil || !validTemplate.MatchString(p.Template) {
			return time.Second
		}
		if cleanPicks(w.dir, p.files(w.dir)) != nil {
			return time.Second
		}
		w.info, w.plan, w.selected = info, p, map[string]selection{}
		clear(w.pending)
		w.nextCheck = time.Now().Add(time.Minute)
	}
	ctx, cancel := context.WithTimeout(parent, 2*time.Second)
	defer cancel()
	// 额外核对防火墙全表重建与策略路由冲突. 冲突时通知网络监控重新生成原代理配置.
	if time.Now().After(w.nextCheck) {
		if _, err := Allocate(ctx, w.dir, nil); err != nil {
			os.Remove(path)
			return time.Second
		}
		w.nextCheck = time.Now().Add(time.Minute)
	}
	partial := filepath.Join(w.dir, "meter.partial")
	if !w.sync(ctx) {
		_ = publish(partial, []byte("partial"))
		return time.Second
	}
	os.Remove(partial)
	return 2 * time.Second
}
