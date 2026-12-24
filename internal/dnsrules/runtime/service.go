package runtime

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"capybara/internal/dnsrules"
	"capybara/internal/dnsstats/model"
	"capybara/internal/layout"
	"capybara/internal/proxy/assets"
)

const (
	Root     = layout.DNS
	Dir      = "/var/run/capybara-dns"
	Socket   = "lookup.sock"
	Listener = "[::]:19058"
)

//go:embed network.uc
var network string

type Service struct {
	current                  atomic.Pointer[snapshot]
	manifest, runDir, binary string
	inspect                  func(context.Context) ([]byte, error)
	apply                    func(context.Context, string, string) error
	stamp, batch             string
	socket                   net.Listener
	done                     chan struct{}
	stats                    statistics
	control                  sync.Mutex
	enhanced                 string
}

// 在回读文件版本和两个监听端点就绪后才确认切换. 更新过程中保留原快照供并发查询.
func Stamp(path, bin string) (string, error) {
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return "", nil
	}
	if err != nil || info.Mode() != 0600 || info.Size() > 1<<20 || info.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) || info.Sys().(*syscall.Stat_t).Nlink != 1 {
		return "", errors.New("DNS 规则文件异常")
	}
	return fmt.Sprintf("%s %d %d %d", filepath.Base(bin), info.Sys().(*syscall.Stat_t).Ino, info.ModTime().UnixNano(), info.Size()), nil
}

func inspect(ctx context.Context) ([]byte, error) {
	// 确认原本地解析入口可连接. procd 在开机或 dnsmasq 重载期间将按计划重试.
	conn, err := (&net.Dialer{Timeout: time.Second}).DialContext(ctx, "tcp4", "127.0.0.1:53")
	if err != nil {
		return nil, err
	}
	conn.Close()
	cmd := exec.CommandContext(ctx, "/usr/bin/ucode", "-")
	cmd.Stdin = strings.NewReader("let fs = require(\"fs\");\n" + assets.LocalDNS + "\n" + network)
	return cmd.Output()
}

func (s *Service) refresh(ctx context.Context) error {
	version, err := Stamp(s.manifest, s.binary)
	if err != nil {
		return err
	}
	old := s.current.Load()
	next := &snapshot{local: map[string]bool{}}
	if old == nil || s.stamp != version {
		next.matcher, err = dnsrules.Load(s.manifest)
		if err != nil {
			return err
		}
	} else {
		next.matcher = old.matcher
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	var env struct{ Local, Ports []string }
	data, err := s.inspect(ctx)
	if err != nil || json.Unmarshal(data, &env) != nil || len(env.Local) == 0 || env.Ports == nil {
		return errors.New("核对本地域名或网络接口失败")
	}
	for _, name := range env.Local {
		next.local[name] = true
	}
	batch, err := rules(env.Ports)
	if err != nil {
		return err
	}
	for _, port := range env.Ports {
		dev, err := net.InterfaceByName(port)
		if err != nil {
			return err
		}
		addrs, err := dev.Addrs()
		if err != nil {
			return err
		}
		for _, address := range addrs {
			if prefix, err := netip.ParsePrefix(address.String()); err == nil && prefix.Bits() > 0 {
				next.prefixes = append(next.prefixes, prefix)
			}
		}
	}
	if check, err := Stamp(s.manifest, s.binary); err != nil || check != version {
		return errors.New("DNS 规则正在更新")
	}
	if err := s.apply(ctx, batch, s.batch); err != nil {
		return err
	}
	s.current.Store(next)
	tmp := s.runDir + "/ready.new"
	if err := os.WriteFile(tmp, []byte(version), 0600); err != nil {
		return err
	}
	if err := os.Rename(tmp, s.runDir+"/ready"); err != nil {
		return err
	}
	s.stamp, s.batch = version, batch
	return nil
}

func Start(ctx context.Context) (*Service, error) {
	if err := os.Mkdir(Dir, 0700); err != nil && !os.IsExist(err) {
		return nil, err
	}
	st, err := os.Lstat(Dir)
	if err != nil || !st.IsDir() || st.Mode().Perm() != 0700 || st.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) {
		return nil, errors.New("DNS 运行目录异常")
	}
	s := &Service{manifest: Root + "/rules", runDir: Dir, binary: os.Args[0], inspect: inspect, apply: firewall, done: make(chan struct{}), enhanced: model.EnhancedPath}
	path := Dir + "/" + Socket
	if info, err := os.Lstat(path); err == nil && info.Mode()&os.ModeSocket != 0 {
		os.Remove(path)
	}
	s.socket, err = net.Listen("unix", path)
	if err != nil {
		return nil, err
	}
	if err = s.refresh(ctx); err != nil {
		s.socket.Close()
		return nil, err
	}
	s.syncStats()
	go s.serveProxy()
	return s, nil
}

// 即使防火墙正在重建, 也仅为受管接口的直连网段和本机提供解析.
func (s *Service) Allows(peer netip.Addr) bool {
	if peer.IsLoopback() {
		return true
	}
	for _, prefix := range s.current.Load().prefixes {
		if prefix.Contains(peer) {
			return true
		}
	}
	return false
}

// netifd 与系统配置事件主动刷新. 定期核查覆盖自定义 hosts 文件, 租约和防火墙重建.
func (s *Service) Watch(ctx context.Context, events <-chan os.Signal) {
	go s.watchStats(ctx)
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-events:
		}
		if err := s.refresh(ctx); err != nil && ctx.Err() == nil {
			log.Print(err)
		}
	}
}

func (s *Service) Close() {
	s.socket.Close()
	<-s.done
}

func Cleanup(ctx context.Context) error {
	if err := firewall(ctx, "", ""); err != nil {
		return err
	}
	if err := os.Remove(Dir + "/ready"); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}
