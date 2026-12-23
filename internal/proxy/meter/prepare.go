package meter

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var placeholder = []byte(`{"proxies":[{"name":"pending","type":"reject"}]}`)
var validTemplate = regexp.MustCompile(`^[a-f0-9]{64}$`)
var validMAC = regexp.MustCompile(`^[0-9a-f][02468ace](:[0-9a-f]{2}){5}$`)

type input struct {
	Config   object
	Template string
	Names    map[string]string
	Pairs    []string
}

// 入口只接受 network.uc 写在私有目录中的本轮快照. 上层已经持有网络变更锁.
func buildPlan(data []byte) (*planner, error) {
	var in input
	if json.Unmarshal(data, &in) != nil || !validTemplate.MatchString(in.Template) {
		return nil, badPlan
	}
	p, err := newPlanner(in.Config, in.Names)
	if err != nil {
		return nil, err
	}
	p.Template = in.Template
	owners := make(map[string]string, len(in.Pairs))
	for _, pair := range in.Pairs {
		mac, addr, ok := strings.Cut(pair, " . ")
		if !ok || !validMAC.MatchString(mac) || owners[addr] != "" {
			return nil, badPlan
		}
		owners[addr] = mac
	}
	if err = p.dispatch(owners); err != nil {
		return nil, err
	}
	return p, nil
}

func Prepare(ctx context.Context, dir string) error {
	data, err := os.ReadFile(filepath.Join(dir, "meter.in"))
	if err != nil {
		return err
	}
	p, err := buildPlan(data)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Join(dir, "picked"), 0700); err != nil {
		return err
	}
	marks, err := Allocate(ctx, dir, p.bindings)
	if err != nil {
		return err
	}
	p.apply(dir, marks)
	for file := range p.files(dir) {
		if _, err := os.Stat(file); errors.Is(err, os.ErrNotExist) {
			if err := publish(file, placeholder); err != nil {
				return err
			}
		} else if err != nil {
			return err
		}
	}
	out, err := json.Marshal(p.config)
	if err != nil {
		return err
	}
	if err := publish(filepath.Join(dir, "meter.out"), out); err != nil {
		return err
	}
	next, err := json.Marshal(p.plan)
	if err != nil {
		return err
	}
	return publish(filepath.Join(dir, "meter.ready"), next)
}

func (p plan) files(dir string) map[string]bool {
	files := map[string]bool{}
	for _, r := range p.Routes {
		for _, id := range r.Subscriptions {
			files[r.file(dir, p.Template, id)] = true
		}
	}
	return files
}

// 只清理本服务在内存盘发布的节点副本. 由配置确认后的首次同步及停用流程调用.
func cleanPicks(dir string, keep map[string]bool) error {
	files, err := filepath.Glob(filepath.Join(dir, "picked", "*.yaml"))
	if err != nil {
		return err
	}
	for _, file := range files {
		if !keep[file] {
			if err := os.Remove(file); err != nil && !os.IsNotExist(err) {
				return err
			}
		}
	}
	return nil
}

func Shutdown(ctx context.Context, dir string) error {
	if err := Stop(ctx, dir); err != nil {
		return err
	}
	return cleanPicks(dir, nil)
}

// 临时文件与目标同目录, 只在内容改变时替换, 避免触发内核重复加载节点.
func publish(name string, data []byte) error {
	if before, err := os.ReadFile(name); err == nil && bytes.Equal(data, before) {
		return nil
	}
	tmp, err := os.CreateTemp(filepath.Dir(name), ".pick-")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(data)
	if e := tmp.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp.Name(), name)
}
