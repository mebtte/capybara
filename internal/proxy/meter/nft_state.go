package meter

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

func nftLock(ctx context.Context, dir string) (func(), error) {
	f, err := os.OpenFile(filepath.Join(dir, "meter.lock"), os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return nil, err
	}
	for ctx.Err() == nil {
		err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			return func() { f.Close() }, nil
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) {
			f.Close()
			return nil, err
		}
		select {
		case <-ctx.Done():
		case <-time.After(20 * time.Millisecond):
		}
	}
	f.Close()
	return nil, ctx.Err()
}

func (m *nftMeter) load() error {
	st, err := os.Lstat(m.file)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !st.Mode().IsRegular() || st.Size() > 32<<20 {
		return errNFTConflict
	}
	b, err := os.ReadFile(m.file)
	if err != nil {
		return err
	}
	if json.Unmarshal(b, &m.state) != nil {
		return errNFTConflict
	}
	if token, err := hex.DecodeString(m.state.Epoch); err != nil || len(token) != 12 {
		return errNFTConflict
	}
	if m.state.Installed < 0 || m.state.Installed > len(m.state.Entries) {
		return errNFTConflict
	}
	_, err = m.state.merge(nil, false)
	return err
}

func (m *nftMeter) save() error {
	data, err := json.Marshal(m.state)
	if err != nil {
		return err
	}
	return publish(m.file, data)
}

// 编号从 1 到 65535. 即使订阅被删除也保留本次启动中已使用的编号, 让旧连接自然结束.
func (s *nftState) merge(list []Binding, allocate bool) (map[Key]uint32, error) {
	used, byKey := map[uint32]bool{}, map[Key]int{}
	for i, e := range s.Entries {
		if !nftValid(e.Binding) || used[e.Mark] {
			return nil, errNFTConflict
		}
		if _, ok := byKey[e.Key]; ok {
			return nil, errNFTConflict
		}
		used[e.Mark] = true
		byKey[e.Key] = i
	}
	result := make(map[Key]uint32, len(list))
	next := nftFlag + 0x100
	for _, b := range list {
		if allocate && b.Mark != 0 {
			return nil, errNFTConflict
		}
		i, ok := byKey[b.Key]
		if ok {
			mark := s.Entries[i].Mark
			if !allocate && mark != b.Mark {
				return nil, errNFTConflict
			}
			s.Entries[i].Name = b.Name
			result[b.Key] = mark
			continue
		}
		if allocate {
			for used[next] {
				next += 0x100
			}
			if next > nftMask {
				return nil, errors.New("代理流量标记已用尽")
			}
			b.Mark = next
		}
		if !nftValid(b) || used[b.Mark] {
			return nil, errNFTConflict
		}
		used[b.Mark] = true
		byKey[b.Key] = len(s.Entries)
		s.Entries = append(s.Entries, nftEntry{Binding: b})
		result[b.Key] = b.Mark
	}
	return result, nil
}

func nftValid(b Binding) bool {
	return b.Mark&^nftMask == 0 && b.Mark&nftFlag != 0 && b.Mark != nftFlag && b.Source != "" && b.Subscription != ""
}
