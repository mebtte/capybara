package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"capybara/internal/openwrt"
	"capybara/internal/proxy"
	"capybara/internal/webdav"
)

const proxyPath = sessionPath + "/proxy"

type proxyManager interface {
	Traffic(context.Context) (proxy.TrafficSnapshot, error)
	State(context.Context) (proxy.State, error)
	Devices() ([]proxy.Device, error)
	DeviceProxyRunning(context.Context) (bool, error)
	ProgramUpdateProxy(context.Context, string) (*url.URL, error)
	Check(proxy.Command) error
	UploadSize(revision string) (int64, error)
	Execute(context.Context, proxy.Command, io.Reader, func(proxy.Progress)) error
	Recover(context.Context) error
	Pending() bool
}

func proxyError(w http.ResponseWriter, err error) {
	code := http.StatusBadRequest
	switch {
	case errors.Is(err, proxy.ErrChanged):
		code = http.StatusPreconditionFailed
	case errors.Is(err, proxy.ErrConflict), errors.Is(err, proxy.ErrReferenced), errors.Is(err, proxy.ErrOffline):
		code = http.StatusConflict
	case errors.Is(err, proxy.ErrBusy):
		code = http.StatusLocked
	case errors.Is(err, proxy.ErrStorage), errors.Is(err, context.DeadlineExceeded):
		code = http.StatusServiceUnavailable
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": proxyMessage(err)})
}

func proxyMessage(err error) string {
	var path *os.PathError
	switch {
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled):
		return "操作超时或中断, 请稍后重试"
	case errors.As(err, &path):
		return proxy.ErrStorage.Error()
	}
	return err.Error()
}

// 按来源 ID 选择单个节点或整个订阅, 用显式的 all 区分整订阅和漏填节点名.
type proxyMembers []proxy.Member

func (rows *proxyMembers) UnmarshalJSON(data []byte) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	if start, err := dec.Token(); err != nil || start != json.Delim('[') {
		return proxy.ErrInvalid
	}
	*rows = proxyMembers{}
	for dec.More() {
		var m proxy.Member
		var node *string
		var all *bool
		if !decodeFields(dec, map[string]any{
			"subscription": &m.Subscription, "node": &optionalField{&node}, "all": &optionalField{&all},
		}) || m.Subscription == "" {
			return proxy.ErrInvalid
		}
		switch {
		case node != nil && *node != "" && all == nil:
			m.Node = *node
		case all != nil && *all && node == nil:
			m.All = true
		default:
			return proxy.ErrInvalid
		}
		*rows = append(*rows, m)
	}
	if end, err := dec.Token(); err != nil || end != json.Delim(']') {
		return proxy.ErrInvalid
	}
	return nil
}

// 添加时省略 original. 编辑和删除按原地址, 出口和备注核对, 嵌套字段同样逐项校验.
func readProxyRule(q *proxy.Command, original json.RawMessage) bool {
	valid := func(mode, value string) bool {
		return (mode == "direct" || mode == "proxy") && strings.TrimSpace(value) != ""
	}
	if q.Revision == "" || (q.Action == "rule" && !valid(q.Mode, q.Value)) {
		return false
	}
	if original == nil {
		return q.Action == "rule"
	}
	var before proxy.RuleEntry
	if !decodeFields(json.NewDecoder(bytes.NewReader(original)), map[string]any{
		"mode": &before.Mode, "value": &before.Value, "remark": &optionalField{&before.Remark},
	}) || !valid(before.Mode, before.Value) {
		return false
	}
	q.Original = &before
	return true
}

// 分动作列出允许的字段. 缺失, 重复, 额外字段在进入系统写锁前拒绝.
func readProxyCommand(w http.ResponseWriter, r *http.Request) (proxy.Command, bool) {
	var q proxy.Command
	kind, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if kind != "application/json" {
		w.WriteHeader(http.StatusUnsupportedMediaType)
		return q, false
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 256<<10))
	var head struct {
		Action string `json:"action"`
	}
	if err != nil || json.Unmarshal(data, &head) != nil {
		w.WriteHeader(400)
		return q, false
	}
	var revision, updateTarget *string
	var enabled, fallback *bool
	var original json.RawMessage
	fields := map[string]any{"action": &q.Action, "revision": &revision}
	switch head.Action {
	case "subscription":
		fields["id"] = &optionalField{&q.ID}
		fields["name"] = &q.Name
		fields["url"] = &optionalField{&q.URL}
		fields["autoUpdate"] = &optionalField{&q.AutoUpdate}
		fields["updateHours"] = &optionalField{&q.UpdateHours}
	case "group":
		fields["id"] = &optionalField{&q.ID}
		fields["name"] = &q.Name
		fields["strategy"] = &q.Strategy
		fields["members"] = (*proxyMembers)(&q.Members)
	case "subscription-order", "group-order":
		fields["ids"] = &q.IDs
	case "device":
		fields["mac"] = &q.MAC
		fields["mode"] = &q.Mode
		fields["target"] = &q.Target
	case "node-dns":
		fields["enabled"] = &enabled
		fields["fallback"] = &fallback
		fields["strategy"] = &q.Strategy
		fields["providers"] = (*nodeDNSProviders)(&q.Providers)
	case "rules":
		fields["direct"] = &q.Direct
		fields["proxy"] = &q.Proxy
	case "rule":
		fields["mode"] = &q.Mode
		fields["value"] = &q.Value
		// 编辑时省略备注表示沿用原值, 空字符串表示清除.
		fields["remark"] = &optionalField{&q.Remark}
		fields["original"] = &optionalField{&original}
	case "delete-rule":
		fields["original"] = &original
	case "rule-update-target", "program-update-target":
		// 明确提交空字符串才切回直连, 区分 JSON null.
		fields["target"] = &updateTarget
	case "delete", "refresh", "test":
		fields["id"] = &q.ID
	case "install", "check-update", "update", "start", "repair", "stop", "uninstall", "rollback", "refresh-rules":
	default:
		w.WriteHeader(400)
		return q, false
	}
	if !decodeFields(json.NewDecoder(bytes.NewReader(data)), fields) || revision == nil || (*revision != "" && !openwrt.ValidRevision(*revision)) {
		w.WriteHeader(400)
		return q, false
	}
	q.Revision = *revision
	if q.Action == "node-dns" {
		if q.Revision == "" || enabled == nil || fallback == nil {
			w.WriteHeader(http.StatusBadRequest)
			return q, false
		}
		q.Enabled, q.Fallback = *enabled, *fallback
		if !q.NodeDNS().Valid() {
			w.WriteHeader(http.StatusBadRequest)
			return q, false
		}
	}
	if (q.Action == "subscription-order" || q.Action == "group-order") && (q.Revision == "" || len(q.IDs) == 0) {
		w.WriteHeader(http.StatusBadRequest)
		return q, false
	}
	if (q.Action == "rule" || q.Action == "delete-rule") && !readProxyRule(&q, original) {
		w.WriteHeader(http.StatusBadRequest)
		return q, false
	}
	if q.Action == "rule-update-target" || q.Action == "program-update-target" {
		if updateTarget == nil || q.Action == "program-update-target" && *updateTarget != "" && !proxy.ValidOutletID(*updateTarget) {
			w.WriteHeader(400)
			return q, false
		}
		q.Target = *updateTarget
	}
	return q, true
}

func (a *api) proxyRequest(w http.ResponseWriter, r *http.Request) {
	if !a.authorizeUpdate(w, r) {
		return
	}
	if r.Method == http.MethodGet {
		a.writeProxyState(w, r, 200)
		return
	}
	q, ok := readProxyCommand(w, r)
	if !ok {
		return
	}
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(95 * time.Second))
	switch q.Action {
	case "subscription", "group", "subscription-order", "group-order", "device", "delete", "rules", "rule", "delete-rule", "rule-update-target", "program-update-target", "node-dns":
		finish := a.beginActivity(w, sharedChange)
		if finish == nil {
			proxyError(w, proxy.ErrBusy)
			return
		}
		err := a.saveProxy(r.Context(), q)
		finish()
		if err != nil {
			proxyError(w, err)
			return
		}
		a.writeProxyState(w, r, 200)
	default:
		a.startProxy(w, r, q, nil)
	}
}

func (a *api) saveProxy(ctx context.Context, q proxy.Command) error {
	if q.Action == "device" {
		a.history.edits.RLock()
		defer a.history.edits.RUnlock()
	}
	ctx, cancel := context.WithTimeout(ctx, 50*time.Second)
	defer cancel()
	err := a.proxy.Execute(ctx, q, nil, nil)
	a.proxyResult(err)
	if err == nil && (q.Action == "subscription" || q.Action == "delete" || q.Action == "device" && q.Mode == "direct") {
		a.sampleProxyUsage(ctx)
	}
	if err == nil {
		switch q.Action {
		case "rules", "rule", "delete-rule":
			a.syncAfterSave(ctx, false)
		case "subscription", "group", "subscription-order", "group-order", "delete":
			a.syncResource(ctx, webdav.ProxyOutlets)
		}
	}
	return err
}

func (a *api) writeProxyState(w http.ResponseWriter, r *http.Request, status int) {
	// 先取任务状态, 避免较慢的内核查询把旧配置与刚完成的任务一起返回.
	task := a.proxyTask.current()
	s, err := a.proxy.State(r.Context())
	if err != nil {
		proxyError(w, err)
		return
	}
	s.Task = task
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(s)
}

// 原样接收固定大小的官方压缩包, 私有临时文件在交给后台任务之前解除目录引用.
func (a *api) proxyUpload(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		w.WriteHeader(405)
		return
	}
	auth := r.Clone(r.Context())
	auth.URL.RawQuery = ""
	if !a.authorizeUpdate(w, auth) {
		return
	}
	query, err := url.ParseQuery(r.URL.RawQuery)
	rev := query.Get("revision")
	if err != nil || len(query) != 1 || len(query["revision"]) != 1 || !openwrt.ValidRevision(rev) {
		w.WriteHeader(400)
		return
	}
	if !strings.EqualFold(r.Header.Get("Content-Type"), "application/octet-stream") {
		w.WriteHeader(415)
		return
	}
	// 按用户确认的发布版本限制临时文件大小, 上传完成后由 startProxy 再次核对版本.
	size, err := a.proxy.UploadSize(rev)
	if err != nil {
		proxyError(w, err)
		return
	}
	if r.ContentLength != size {
		proxyError(w, proxy.ErrPackage)
		return
	}
	if !a.proxyTask.uploading.CompareAndSwap(false, true) {
		proxyError(w, proxy.ErrBusy)
		return
	}
	defer a.proxyTask.uploading.Store(false)
	ctrl := http.NewResponseController(w)
	_ = ctrl.SetReadDeadline(time.Now().Add(175 * time.Second))
	_ = ctrl.SetWriteDeadline(time.Now().Add(185 * time.Second))
	f, err := os.CreateTemp("", "capybara-mihomo-")
	if err != nil {
		proxyError(w, proxy.ErrStorage)
		return
	}
	if os.Remove(f.Name()) != nil {
		f.Close()
		proxyError(w, proxy.ErrStorage)
		return
	}
	if n, err := io.Copy(f, http.MaxBytesReader(w, r.Body, size)); err != nil || n != size {
		f.Close()
		proxyError(w, proxy.ErrPackage)
		return
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		f.Close()
		proxyError(w, proxy.ErrStorage)
		return
	}
	a.startProxy(w, r, proxy.Command{Action: "upload", Revision: rev}, f)
}
