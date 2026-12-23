package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"time"

	"capybara/internal/openwrt"
)

type hostRecords []openwrt.Host

// 列表中的每一行也严格匹配字段. 只有显式的空数组表示清空全部托管记录.
func (hosts *hostRecords) UnmarshalJSON(data []byte) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	if token, err := dec.Token(); err != nil || token != json.Delim('[') {
		return openwrt.ErrInvalidHosts
	}
	rows := hostRecords{}
	for dec.More() {
		var row openwrt.Host
		if len(rows) >= openwrt.MaxHosts || !decodeFields(dec, map[string]any{"name": &row.Name, "ip": &row.IP}) {
			return openwrt.ErrInvalidHosts
		}
		rows = append(rows, row)
	}
	if end, err := dec.Token(); err != nil || end != json.Delim(']') {
		return openwrt.ErrInvalidHosts
	}
	*hosts = rows
	return nil
}

func (a *api) hosts(w http.ResponseWriter, r *http.Request) {
	if !a.authorizeSetting(w, r) {
		return
	}
	ctx := r.Context()
	var target []openwrt.Host
	if r.Method == http.MethodPut {
		var input hostRecords
		var revision string
		if !readObject(w, r, 96<<10, map[string]any{"hosts": &input, "revision": &revision}) {
			return
		}
		if !openwrt.ValidRevision(revision) {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		var err error
		target, err = openwrt.NormalizeHosts(input)
		if err == nil {
			// 为 UCI 超时后的回读, DNS 重载和必要的回滚预留响应时间.
			_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(30 * time.Second))
			if a.dns != nil {
				err = a.dns.SetHosts(ctx, revision, target)
			} else {
				err = a.router.SetHosts(ctx, revision, target)
			}
		}
		if err != nil {
			switch {
			case errors.Is(err, openwrt.ErrInvalidHosts):
				w.WriteHeader(http.StatusBadRequest)
			case errors.Is(err, openwrt.ErrHostConflict):
				w.WriteHeader(http.StatusConflict)
			case errors.Is(err, openwrt.ErrHostsChanged):
				w.WriteHeader(http.StatusPreconditionFailed)
			case errors.Is(err, openwrt.ErrHostsPending):
				w.WriteHeader(http.StatusLocked)
			default:
				failure(w, err)
			}
			return
		}
	}
	records, err := a.router.Hosts(ctx)
	if err != nil {
		failure(w, err)
		return
	}
	// 写锁释放后列表仍可能变化, 成功响应只确认本次提交的目标.
	if r.Method == http.MethodPut && !slices.Equal(records, target) {
		w.WriteHeader(http.StatusPreconditionFailed)
		return
	}
	if r.Method == http.MethodPut {
		a.syncAfterSave(ctx, true)
	}
	if records == nil {
		records = []openwrt.Host{}
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(struct {
		Hosts    []openwrt.Host `json:"hosts"`
		Revision string         `json:"revision"`
	}{records, openwrt.HostsRevision(records)})
}
