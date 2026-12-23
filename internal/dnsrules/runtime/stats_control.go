package runtime

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"os"
	"strings"
	"syscall"
	"time"

	"capybara/internal/dnsstats/model"
)

// 通过独立的文件描述符读取原子发布的增强开关. 仅识别属主私有的 32 位版本号.
func enhancedToken(path string) string {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return ""
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || st.Mode() != 0600 || st.Size() != 32 || st.Sys().(*syscall.Stat_t).Nlink != 1 || st.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) {
		return ""
	}
	var data [33]byte
	if n, err := io.ReadFull(f, data[:]); n != 32 || err != io.ErrUnexpectedEOF {
		return ""
	}
	token := string(data[:32])
	if strings.Trim(token, "0123456789abcdef") != "" {
		return ""
	}
	return token
}

// 设备请求只访问内存. 定期核对和即时读取共用控制锁, 避免旧版本覆盖刚关闭的状态.
func (s *Service) syncStats() {
	s.control.Lock()
	defer s.control.Unlock()
	token := enhancedToken(s.enhanced)
	s.stats.configure(time.Now(), token)
}

func (s *Service) watchStats(ctx context.Context) {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.syncStats()
		}
	}
}

func (s *Service) writeStats(c net.Conn) {
	c.SetWriteDeadline(time.Now().Add(time.Second))
	s.syncStats()
	json.NewEncoder(c).Encode(s.stats.snapshot(time.Now()))
}

func readStats(ctx context.Context, path string) (model.Snapshot, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	if _, err := os.Lstat(path); os.IsNotExist(err) {
		return model.Snapshot{}, os.ErrNotExist
	}
	var snapshot model.Snapshot
	if err := exchange(ctx, path, []byte{0, 0, statsQuery}, &snapshot, 2<<20, false); err != nil || snapshot.StartedAt <= 0 || len(snapshot.Minutes) == 0 || len(snapshot.Minutes) > 6 {
		if ctx.Err() != nil {
			return model.Snapshot{}, ctx.Err()
		}
		return model.Snapshot{}, unavailable
	}
	return snapshot, nil
}

// Stats 供面板与 cron 读取同一份累积快照. 每分钟内可安全重复读取.
func Stats(ctx context.Context) (model.Snapshot, error) {
	return readStats(ctx, Dir+"/"+Socket)
}
