package rulesync

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"unicode/utf8"

	"capybara/internal/openwrt"
	"capybara/internal/webdav"
)

const formatVersion = 1

type document struct {
	Version int    `json:"version"`
	Rules   []item `json:"rules"`
}

var errFormat = errors.New("WebDAV 同步文件格式错误, 请核对版本和记录")

// 严格检查字段名、重复字段和数组. 缺失或损坏的列表不能视为删除全部规则.
func fields(data []byte, targets map[string]any) bool {
	d := json.NewDecoder(bytes.NewReader(data))
	if t, err := d.Token(); err != nil || t != json.Delim('{') {
		return false
	}
	for d.More() {
		t, err := d.Token()
		key, ok := t.(string)
		if err != nil || !ok || targets[key] == nil || d.Decode(targets[key]) != nil {
			return false
		}
		delete(targets, key)
	}
	delete(targets, "remark")
	if t, err := d.Token(); err != nil || t != json.Delim('}') || len(targets) != 0 {
		return false
	}
	_, err := d.Token()
	return err == io.EOF
}

func (j Job) encode(rows []item) ([]byte, error) {
	if j.resource == webdav.ProxyOutlets {
		return encodeOutlets(rows)
	}
	if j.extended() {
		return j.encodeDNS(rows)
	}
	if j.resource == webdav.Hosts {
		return json.MarshalIndent(struct {
			Version int            `json:"version"`
			Hosts   []openwrt.Host `json:"hosts"`
		}{formatVersion, hostsOf(rows)}, "", "  ")
	}
	return json.MarshalIndent(document{formatVersion, rows}, "", "  ")
}

func (j Job) decode(data []byte) ([]item, error) {
	var header struct {
		Version int `json:"version"`
	}
	if !utf8.Valid(data) || json.Unmarshal(data, &header) != nil {
		return nil, errFormat
	}
	if j.extended() {
		if j.resource == webdav.Hosts && header.Version == 1 {
			rows, err := (Job{resource: webdav.Hosts}).decode(data)
			if err != nil {
				return nil, err
			}
			rows = upgradeHosts(rows)
			return rows, j.validateDNS(rows)
		}
		return j.decodeDNS(data)
	}
	// 先识别格式版本, 以后各版迁移在此分派. 高版本文件留给新版程序.
	if header.Version > formatVersion {
		return nil, errors.New("WebDAV 文件版本较新, 请升级卡皮巴拉后同步")
	}
	if j.resource == webdav.ProxyOutlets {
		return decodeOutlets(data)
	}
	key, limit := "rules", 512
	if j.resource == webdav.Hosts {
		key, limit = "hosts", openwrt.MaxHosts
	}
	var raw []json.RawMessage
	var version int
	if !fields(data, map[string]any{"version": &version, key: &raw}) || version != formatVersion || raw == nil || len(raw) > limit {
		return nil, errFormat
	}
	rows := make([]item, len(raw))
	for i, data := range raw {
		if j.resource == webdav.Hosts {
			var h openwrt.Host
			if !fields(data, map[string]any{"name": &h.Name, "ip": &h.IP}) {
				return nil, errFormat
			}
			rows[i] = hostItem(h)
		} else {
			v := &rows[i]
			remark := &v.Remark
			if !fields(data, map[string]any{"id": &v.ID, "value": &v.Value, "mode": &v.Mode, "remark": &remark}) || remark == nil {
				return nil, errFormat
			}
		}
	}
	return rows, j.validate(rows)
}
