package openwrt

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/netip"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"syscall"

	"capybara/internal/layout"
)

// 按受管网段或无线重载范围记录操作. 无线凭据始终由 UCI 管理.
type wifiJournal struct {
	Action string           `json:"action"`
	Name   string           `json:"name"`
	Zone   wifiZone         `json:"zone"`
	Edit   *wifiEditJournal `json:"edit,omitempty"`
	Reload *wifiReloadScope `json:"reload,omitempty"`
}

type wifiEditJournal struct {
	Target wifiZone `json:"target"`
	Before string   `json:"before"`
	After  string   `json:"after"`
}

var wifiJournalHash = regexp.MustCompile("^[0-9a-f]{64}$")

func (j wifiJournal) valid() bool {
	if j.Reload != nil {
		return j.Action == "reload" && j.Edit == nil && j.Zone == (wifiZone{}) &&
			j.Reload.valid() && j.Name == j.Reload.name()
	}
	if !wifiManagedName.MatchString(j.Name) || !validJournalZone(j.Zone) {
		return false
	}
	switch j.Action {
	case "add", "delete":
		return j.Edit == nil
	case "edit":
		return j.Edit != nil && j.Edit.Target.Gateway == j.Zone.Gateway && validJournalZone(j.Edit.Target) &&
			wifiJournalHash.MatchString(j.Edit.Before) && wifiJournalHash.MatchString(j.Edit.After)
	default:
		return false
	}
}

func validJournalZone(zone wifiZone) bool {
	ip, err := netip.ParseAddr(zone.Gateway)
	if err != nil || !ip.Is4() || !ip.IsPrivate() || !ValidWiFiLimit(zone.Limit) {
		return false
	}
	ports := zone.Ports
	if ports == "" || ports == "80 443" {
		return true
	}
	port, err := strconv.Atoi(strings.TrimPrefix(ports, "80 443 "))
	return err == nil && managementPorts(port) == ports
}

// 编辑和重载记录同时校验内容, 可检测格式仍合法的策略、无线摘要和网卡范围损坏.
func (j wifiJournal) encode() ([]byte, error) {
	data, err := json.Marshal(j)
	if err != nil || j.Edit == nil && j.Reload == nil {
		return data, err
	}
	digest := sha256.Sum256(data)
	return json.Marshal(struct {
		wifiJournal
		Checksum string `json:"checksum"`
	}{j, hex.EncodeToString(digest[:])})
}

// 首次创建时逐级同步目录项, 让操作记录先于任何 UCI 变更落盘.
func (c *Client) wifiJournalDir(create bool) (string, error) {
	data, err := layout.DataDir(c.wifiRoot)
	if err != nil {
		return "", err
	}
	etc, journal := filepath.Join(c.wifiRoot, "/etc"), filepath.Join(data, "wifi-pending")
	for _, dir := range []string{etc, data, journal} {
		info, err := os.Lstat(dir)
		if create && os.IsNotExist(err) {
			if err = os.Mkdir(dir, 0700); err != nil && !os.IsExist(err) {
				return "", err
			}
			if err = syncConfigDir(filepath.Dir(dir)); err != nil {
				return "", err
			}
			info, err = os.Lstat(dir)
		}
		if err != nil {
			return "", err
		}
		if !info.IsDir() || info.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) ||
			info.Mode().Perm()&0022 != 0 || dir != etc && info.Mode().Perm() != 0700 {
			return "", os.ErrPermission
		}
	}
	return journal, nil
}

func (c *Client) saveWiFiJournal(j wifiJournal) error {
	if !j.valid() {
		return os.ErrInvalid
	}
	dir, err := c.wifiJournalDir(true)
	if err != nil {
		return err
	}
	// 同目录私有文件完成同步后原子发布. 同名记录留给上一次操作继续恢复.
	data, err := j.encode()
	if err != nil {
		return err
	}
	path := filepath.Join(dir, j.Name+".json")
	if err := installManagedFile(path, string(data)); err != nil {
		return err
	}
	// 发布后立即按重启时的规则复查文件内容、属主和链接数量.
	if saved, err := readWiFiJournal(path); err != nil {
		return err
	} else if !reflect.DeepEqual(saved, j) {
		return ErrWiFiConflict
	}
	return nil
}

func readWiFiJournal(path string) (wifiJournal, error) {
	var j wifiJournal
	_, err := readManagedFile(path, inspectPrivateRecord, 1024, func(data []byte) bool {
		if json.Unmarshal(data, &j) != nil || !j.valid() || filepath.Base(path) != j.Name+".json" {
			return false
		}
		// 逐字节核对本程序生成的格式, 识别缺失字段、重复键和外部编辑.
		want, err := j.encode()
		return err == nil && bytes.Equal(data, want)
	})
	if err != nil {
		return wifiJournal{}, err
	}
	return j, nil
}

func wifiJournalName(name string) bool {
	id, reload := strings.CutPrefix(name, "reload-")
	return wifiManagedName.MatchString(name) || reload && ValidRevision(id)
}

// 单独读取目标操作的进度, 让其它网段的编辑独立进行.
func (c *Client) pendingWiFiJournal(name string) (*wifiJournal, error) {
	if !wifiJournalName(name) {
		return nil, os.ErrInvalid
	}
	dir, err := c.wifiJournalDir(false)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	j, err := readWiFiJournal(filepath.Join(dir, name+".json"))
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &j, nil
}

// 逐个网段检查, 个别记录损坏时仍返回其余可恢复的操作.
func (c *Client) wifiJournals() ([]wifiJournal, error) {
	dir, err := c.wifiJournalDir(false)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(dir)
	var journals []wifiJournal
	for _, e := range entries {
		name, ok := strings.CutSuffix(e.Name(), ".json")
		if !ok {
			continue
		}
		if !wifiJournalName(name) {
			if err == nil {
				err = os.ErrInvalid
			}
			continue
		}
		j, readErr := readWiFiJournal(filepath.Join(dir, e.Name()))
		if readErr != nil {
			// 损坏记录和读取失败并存时, 优先让后台继续尝试读取.
			if err == nil || err == os.ErrInvalid {
				err = readErr
			}
			continue
		}
		journals = append(journals, j)
	}
	return journals, err
}

func (c *Client) clearWiFiJournal(j wifiJournal) error {
	if !j.valid() {
		return os.ErrInvalid
	}
	dir, err := c.wifiJournalDir(false)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	path := filepath.Join(dir, j.Name+".json")
	current, err := readWiFiJournal(path)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	if err == nil {
		if !reflect.DeepEqual(current, j) {
			return ErrWiFiConflict
		}
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return syncConfigDir(dir)
}

func (c *Client) syncWiFiConfig(packages ...string) error {
	return syncUCIConfig(filepath.Join(c.wifiRoot, "/etc/config"), packages...)
}
