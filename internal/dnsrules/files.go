package dnsrules

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

const MaxRecords = 800000

type Source struct {
	ID     string
	Name   string
	Digest string
	Count  int
}

type Manifest struct {
	Rules   []Rule
	Sources []Source
}

// 清单引用不可变的缓存. 先校验全量内容再切换, 遇到损坏文件时调用方继续使用上一版.
func Load(path string) (*Matcher, error) {
	data, err := os.ReadFile(path)
	var manifest Manifest
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	if len(data) > 0 && (len(data) > 1<<20 || json.Unmarshal(data, &manifest) != nil) {
		return nil, ErrRule
	}
	return manifest.Build(filepath.Dir(path))
}
func (s Manifest) Build(dir string) (*Matcher, error) {
	m := &Matcher{sources: []Source{{ID: ManualSource, Name: "自定义规则"}}}
	if len(s.Sources) > 64 || len(s.Rules) > 256 {
		return nil, ErrRule
	}
	for _, r := range s.Rules {
		if v, err := Normalize(r); err != nil || v != r {
			return nil, ErrRule
		}
		m.add(r, 0)
	}
	count := 0
	for _, source := range s.Sources {
		// 旧清单允许空 ID. 手工来源标识保留给本机规则, 防止统计被错误归类.
		if source.ID == ManualSource || len(source.ID) > 64 || source.Count <= 0 || source.Count > MaxRecords-count {
			return nil, ErrRule
		}
		count += source.Count
		m.sources = append(m.sources, source)
		if err := source.read(dir, m, uint16(len(m.sources)-1)); err != nil {
			return nil, err
		}
	}
	return m, nil
}

func EncodeFeed(rules []Rule) ([]byte, string, error) {
	var b bytes.Buffer
	// 一次分配完整缓存所需空间. 每行另含五个字段分隔符和一个换行符.
	n := 0
	for _, r := range rules {
		n += len(r.Match) + len(r.Action) + len(r.Name) + len(r.IPv4) + len(r.IPv6) + 6
	}
	b.Grow(n)
	for _, r := range rules {
		v, err := Normalize(r)
		if err != nil || !v.Enabled || v != r {
			return nil, "", ErrRule
		}
		for _, s := range []string{r.Match, r.Action, r.Name, r.IPv4, r.IPv6} {
			b.WriteString(s)
			b.WriteByte('\t')
		}
		b.WriteByte('\n')
	}
	hash := sha256.Sum256(b.Bytes())
	return b.Bytes(), hex.EncodeToString(hash[:]), nil
}

func (s Source) read(dir string, m *Matcher, id uint16) error {
	if d, err := hex.DecodeString(s.Digest); err != nil || len(d) != sha256.Size {
		return ErrRule
	}
	f, err := os.OpenFile(filepath.Join(dir, "feed-"+s.Digest), os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > 64<<20 {
		return ErrRule
	}
	hash := sha256.New()
	scanner := bufio.NewScanner(io.TeeReader(f, hash))
	n := 0
	for scanner.Scan() {
		row := scanner.Text()
		var fields [5]string
		for i := range fields {
			fields[i], row, _ = strings.Cut(row, "\t")
		}
		r := Rule{Match: fields[0], Action: fields[1], Name: fields[2], IPv4: fields[3], IPv6: fields[4], Enabled: true}
		if v, err := Normalize(r); err != nil || v != r || n >= s.Count {
			return ErrRule
		}
		// 常驻拦截和放行索引只引用域名, 避免保留每行的动作与分隔符.
		if r.Action != "map" {
			r.Name = strings.Clone(r.Name)
		}
		m.add(r, id)
		n++
	}
	if scanner.Err() != nil || n != s.Count || hex.EncodeToString(hash.Sum(nil)) != s.Digest {
		return ErrRule
	}
	return nil
}
