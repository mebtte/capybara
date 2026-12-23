package meter

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// 同步只访问自管的回环控制器. 订阅凭据与节点配置只在本机内存目录流转.
var local = &http.Client{
	Transport:     &http.Transport{IdleConnTimeout: 15 * time.Second},
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	Timeout:       1500 * time.Millisecond,
}

type groups map[string]struct{ Now string }

func (p plan) controller(ctx context.Context, provider string) groups {
	method, path := http.MethodGet, "/proxies"
	if provider != "" {
		method, path = http.MethodPut, "/providers/proxies/"+provider
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://127.0.0.1:19091"+path, nil)
	if err != nil {
		return nil
	}
	req.Header.Set("Authorization", "Bearer "+p.Secret)
	resp, err := local.Do(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	if provider != "" && resp.StatusCode == 204 {
		return groups{}
	}
	var result struct{ Proxies groups }
	if resp.StatusCode != 200 || json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(&result) != nil {
		return nil
	}
	return result.Proxies
}

type selection struct {
	name    string
	file    os.FileInfo
	invalid bool
}

func same(a, b os.FileInfo) bool {
	return a != nil && b != nil && os.SameFile(a, b) && a.Size() == b.Size() && a.ModTime() == b.ModTime()
}

func readNodes(path string) map[string][]byte {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > nodeCacheLimit {
		return nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	return selectedNodes(data)
}

// 套用选中节点前同时核对原始目标, 来源订阅和缓存版本. 同名换密码也会重新发布.
// 仅在本轮内复用解析结果, 每次同步结束即可释放其余节点.
func (w *watcher) picks(live groups) (map[string][]byte, map[string]bool, bool) {
	// 一轮可涉及多份大订阅. 解析后仅保留实际被选中的少数节点.
	wanted := map[string]map[string][]byte{}
	for _, r := range w.Routes {
		id, name, ok := strings.Cut(live[r.Target].Now, ":")
		if ok && w.Caches[id] != "" {
			if wanted[id] == nil {
				wanted[id] = map[string][]byte{}
			}
			wanted[id][name] = nil
		}
	}
	loaded := map[string]bool{}
	changes := map[string][]byte{}
	retry := map[string]bool{}
	done := map[string]bool{}
	ok := true
	for _, r := range w.Routes {
		now := live[r.Target].Now
		if now == "" {
			ok = false
			continue
		}
		id, name, _ := strings.Cut(now, ":")
		empty := now == "DIRECT" || now == "REJECT"
		if done[r.Target] {
			continue
		}
		done[r.Target] = true
		path := filepath.Join(w.root, "data", w.Caches[id])
		var file os.FileInfo
		if !empty && slices.Contains(r.Subscriptions, id) {
			file, _ = os.Lstat(path)
		}
		last := w.selected[r.Target]
		if last.name == now && (empty || same(last.file, file)) {
			if last.invalid {
				ok = false
			}
			continue
		}
		var data []byte
		if file != nil {
			if !loaded[id] {
				nodes := readNodes(path)
				for target := range wanted[id] {
					wanted[id][target] = nodes[target]
				}
				loaded[id] = true
			}
			data = wanted[id][name]
		}
		// 缓存异常时撤下旧副本, 同一份损坏内容在下一次文件变化后再解析.
		invalid := !empty && data == nil
		w.selected[r.Target] = selection{now, file, invalid}
		if invalid {
			ok = false
		}
		for _, sub := range r.Subscriptions {
			dest := r.file(w.dir, w.Template, sub)
			if sub == id && data != nil {
				changes[dest] = data
			} else {
				changes[dest] = placeholder
			}
		}
	}
	for _, r := range w.Routes {
		if live[r.Group].Now != w.expected(r, live) {
			retry[r.Group] = true
		}
	}
	return changes, retry, ok
}

func (w *watcher) expected(r route, live groups) string {
	now := live[r.Target].Now
	if now == "" || now == "REJECT" || now == "DIRECT" || w.selected[r.Target].invalid {
		return r.Target
	}
	return pickedPrefix + now
}

func (w *watcher) sync(ctx context.Context) bool {
	if len(w.Routes) == 0 {
		return true
	}
	live := w.controller(ctx, "")
	if live == nil {
		return false
	}
	changes, retry, ok := w.picks(live)
	if len(changes) == 0 && len(retry) == 0 && len(w.pending) == 0 {
		return ok
	}
	// 先发布新节点, 再撤下上个订阅. 在途连接继续携带旧订阅的标记.
	changed := map[string]bool{}
	for _, clear := range []bool{false, true} {
		for file, data := range changes {
			if bytes.Equal(data, placeholder) != clear {
				continue
			}
			if before, err := os.ReadFile(file); err == nil && bytes.Equal(before, data) {
				continue
			}
			if publish(file, data) != nil {
				w.selected = map[string]selection{}
				return false
			}
			changed[file] = true
		}
	}
	// 即使节点名称相同, 也要在控制器确认凭据更换后才结束重试.
	if w.pending == nil {
		w.pending = map[string]bool{}
	}
	for _, r := range w.Routes {
		for _, sub := range r.Subscriptions {
			if changed[r.file(w.dir, w.Template, sub)] || retry[r.Group] {
				w.pending[r.provider(sub)] = true
			}
		}
	}
	for name := range w.pending {
		if w.controller(ctx, name) != nil {
			delete(w.pending, name)
		}
		if ctx.Err() != nil {
			return false
		}
	}
	current := w.controller(ctx, "")
	for _, r := range w.Routes {
		if current[r.Target].Now == "" || current[r.Group].Now != w.expected(r, current) {
			return false
		}
	}
	return ok && len(w.pending) == 0
}
