package dnsrelay

import (
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"time"

	"capybara/internal/dnsstats/model"
)

// 在 DNS 监听就绪后向本机采样器提供只读快照. 统计端口不可用时继续提供 DNS.
func (d *dohRuntime) serveStats() func() {
	path := filepath.Join(d.dir, model.RelaySocket)
	if st, err := os.Lstat(path); err == nil && st.Mode()&os.ModeSocket != 0 {
		// 重启时清理上次进程异常退出留下的套接字.
		os.Remove(path)
	}
	listener, err := net.Listen("unix", path)
	if err != nil {
		return func() {}
	}
	if os.Chmod(path, 0600) != nil {
		listener.Close()
		return func() {}
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			conn.SetWriteDeadline(time.Now().Add(250 * time.Millisecond))
			json.NewEncoder(conn).Encode(d.stats())
			conn.Close()
		}
	}()
	return func() {
		listener.Close()
		<-done
	}
}
