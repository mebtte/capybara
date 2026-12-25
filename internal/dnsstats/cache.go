package dnsstats

import (
	"compress/zlib"
	"encoding/json"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"syscall"

	"capybara/internal/dnsstats/model"
	"capybara/internal/layout"
)

const (
	maxPendingSize = 8 << 20
	maxPendingRaw  = 32 << 20
	maxMinutes     = 120
)

// /var/run 中采样缓冲和锁均归服务账号所有. 只在采样时创建目录.
func privateDir(dir string) error {
	if !layout.TrustedDir(filepath.Dir(dir)) {
		return os.ErrPermission
	}
	if err := os.Mkdir(dir, 0700); err != nil && !os.IsExist(err) {
		return err
	}
	return checkDir(dir)
}

func checkDir(dir string) error {
	st, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if st.Mode() != os.ModeDir|0700 || st.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) {
		return os.ErrPermission
	}
	return nil
}

func (c Collector) load() (pending, error) {
	p := pending{Minutes: map[int64]*model.Minute{}}
	if err := checkDir(c.Dir); os.IsNotExist(err) {
		return p, nil
	} else if err != nil {
		return p, err
	}
	f, err := os.OpenFile(filepath.Join(c.Dir, fileName), os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if os.IsNotExist(err) {
		return p, nil
	}
	if err != nil {
		return p, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || st.Mode() != 0600 || st.Size() > maxPendingSize || st.Sys().(*syscall.Stat_t).Nlink != 1 || st.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) {
		return p, os.ErrPermission
	}
	reader, err := zlib.NewReader(f)
	if err != nil {
		return p, err
	}
	defer reader.Close()
	raw := &io.LimitedReader{R: reader, N: maxPendingRaw + 1}
	d := json.NewDecoder(raw)
	if d.Decode(&p) != nil || len(p.Previous) > 6 {
		return pending{}, os.ErrInvalid
	}
	for {
		var v model.Minute
		err := d.Decode(&v)
		if err == io.EOF && raw.N > 0 {
			return p, nil
		}
		if err != nil || v.At <= 0 || v.At%60 != 0 || p.Minutes[v.At] != nil || len(p.Minutes) >= maxMinutes {
			return pending{}, os.ErrInvalid
		}
		p.Minutes[v.At] = &v
	}
}

type budgetWriter struct {
	w    io.Writer
	left int
}

func (b *budgetWriter) Write(p []byte) (int, error) {
	if len(p) > b.left {
		return 0, os.ErrInvalid
	}
	n, err := b.w.Write(p)
	b.left -= n
	return n, err
}

// 游标和各分钟分开编解码. 即使整批长域名每分钟都命中, 编解码缓冲也只需容纳单条记录.
func encodePending(f *os.File, p pending) error {
	if len(p.Minutes) > maxMinutes || len(p.Previous) > 6 {
		return os.ErrInvalid
	}
	compressed := &budgetWriter{f, maxPendingSize}
	w, err := zlib.NewWriterLevel(compressed, zlib.BestSpeed)
	if err != nil {
		return err
	}
	raw := &budgetWriter{w, maxPendingRaw}
	enc := json.NewEncoder(raw)
	if err := enc.Encode(p); err != nil {
		return err
	}
	// 超大配置频繁替换时优先保留最新明细. 为所有分钟的总计和压缩末尾预留空间.
	times := slices.Sorted(maps.Keys(p.Minutes))
	slices.Reverse(times)
	for _, at := range times {
		v := *p.Minutes[at]
		if v.At != at || at <= 0 || at%60 != 0 {
			return os.ErrInvalid
		}
		if raw.left < 1<<20 || compressed.left < 1<<20 {
			v.Hits, v.SubscriptionHits, v.Sources = nil, nil, nil
			v.Domains, v.Devices = nil, nil
		}
		if err := enc.Encode(v); err != nil {
			return err
		}
	}
	return w.Close()
}

func (c Collector) save(p pending) error {
	f, err := os.CreateTemp(c.Dir, ".minute-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = encodePending(f, p)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), filepath.Join(c.Dir, fileName))
}

func (c Collector) clear() error {
	err := os.Remove(filepath.Join(c.Dir, fileName))
	if os.IsNotExist(err) {
		return nil
	}
	return err
}
