package openwrt

import (
	"bufio"
	"context"
	"io"
	"math/rand/v2"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"capybara/internal/doh"
	"golang.org/x/net/dns/dnsmessage"
)

// OpenWrt 还会加载外部片段. 检查默认转发项和额外的上游文件, 保留分域规则.
type dohIncludes struct {
	client                                *Client
	expected                              dohUpstream
	seen                                  map[string]bool
	remaining                             int64
	encrypted, strict, parallel, noResolv bool
}

func (c *Client) inspectDoHDNS(u dohUpstream, verify bool) error {
	files, err := filepath.Glob(c.dohPath("/var/etc/dnsmasq.conf.*"))
	if err != nil || len(files) > 1 {
		return doh.ErrConflict
	}
	d := dohIncludes{client: c, expected: u, seen: map[string]bool{}, remaining: 4 << 20}
	if len(files) == 0 {
		if verify {
			return doh.ErrConfig
		}
		if _, err := os.Lstat(c.dohPath("/etc/dnsmasq.conf")); os.IsNotExist(err) {
			return nil
		}
		return d.check(c.dohPath("/etc/dnsmasq.conf"), false)
	}
	if err := d.check(files[0], true); err != nil {
		return err
	}
	if verify && (!d.noResolv || !d.encrypted || d.strict != (u.Strict == "1") || d.parallel != (u.All == "1")) {
		return doh.ErrConfig
	}
	return nil
}

func (d *dohIncludes) check(path string, main bool) error {
	if d.seen[path] {
		return nil
	}
	if len(d.seen) >= 128 {
		return doh.ErrConflict
	}
	d.seen[path] = true
	f, err := openConfigFile(path, false)
	if err != nil {
		return doh.ErrConflict
	}
	defer f.Close()
	// 逐行处理大型域名分流列表, 限制一次核对的读取量.
	info, err := f.Stat()
	if err != nil || info.Size() > d.remaining {
		return doh.ErrConflict
	}
	d.remaining -= info.Size()
	reader := io.LimitedReader{R: f, N: info.Size() + 1}
	scanner := bufio.NewScanner(&reader)
	for scanner.Scan() {
		key, raw, _ := strings.Cut(strings.TrimSpace(scanner.Text()), "=")
		value := strings.Trim(strings.TrimSpace(raw), `"`)
		switch strings.TrimSpace(key) {
		case "server", "local":
			if strings.HasPrefix(value, "/") && !strings.HasPrefix(value, "/#/") {
				continue
			}
			if !main || !slices.Contains(d.expected.Server, value) {
				return doh.ErrConflict
			}
		case "servers-file":
			if !main || value != dohServers || d.expected.ServersFile != value {
				return doh.ErrConflict
			}
			d.encrypted = true
		case "no-resolv":
			d.noResolv = true
		case "strict-order":
			d.strict = true
		case "all-servers":
			d.parallel = true
		case "conf-script":
			return doh.ErrConflict
		case "conf-file", "conf-dir":
			name, _, _ := strings.Cut(value, ",")
			if !filepath.IsAbs(name) || filepath.Clean(name) != name {
				return doh.ErrConflict
			}
			name = d.client.dohPath(name)
			if strings.TrimSpace(key) == "conf-file" {
				if err := d.check(name, false); err != nil {
					return err
				}
				continue
			}
			entries, err := os.ReadDir(name)
			if err != nil {
				return doh.ErrConflict
			}
			for _, entry := range entries {
				item := entry.Name()
				if entry.IsDir() || strings.HasPrefix(item, ".") || strings.HasSuffix(item, "~") {
					continue
				}
				if err := d.check(filepath.Join(name, item), false); err != nil {
					return err
				}
			}
		}
	}
	if scanner.Err() != nil || reader.N == 0 {
		return doh.ErrConflict
	}
	return nil
}

// 直接查询 53 端口, 跳过 Go 的 hosts 查询和系统解析器缓存.
func localDoHQuery(ctx context.Context, address string) bool {
	conn, err := (&net.Dialer{}).DialContext(ctx, "udp4", address)
	if err != nil {
		return false
	}
	defer conn.Close()
	defer context.AfterFunc(ctx, func() { conn.Close() })()
	conn.SetDeadline(time.Now().Add(2 * time.Second))
	q := dnsmessage.Question{Name: dnsmessage.MustNewName(doh.TestDomain + "."), Type: dnsmessage.TypeA, Class: dnsmessage.ClassINET}
	query := dnsmessage.Message{Header: dnsmessage.Header{ID: uint16(rand.Uint32()), RecursionDesired: true}, Questions: []dnsmessage.Question{q}}
	raw, err := query.Pack()
	if err != nil {
		return false
	}
	if _, err := conn.Write(raw); err != nil {
		return false
	}
	buf := make([]byte, 4096)
	n, err := conn.Read(buf)
	var msg dnsmessage.Message
	return err == nil && msg.Unpack(buf[:n]) == nil && msg.ID == query.ID && msg.Response && !msg.Truncated &&
		len(msg.Questions) == 1 && msg.Questions[0] == q && msg.RCode == dnsmessage.RCodeSuccess && len(msg.Answers) > 0
}
