package meter

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
)

// Key 按设备来源和实际订阅归属节点连接, 名称变更沿用同一份计数.
type Key struct {
	Source, Subscription string
}

type Binding struct {
	Key
	Name string
	Mark uint32
}

type Counter struct {
	Key
	Name             string
	Upload, Download uint64
}

type Snapshot struct {
	Epoch  string
	Counts []Counter
}

const (
	nftTable        = "inet capybara_proxy_meter"
	nftMask  uint32 = 0x10ffff00
	nftFlag  uint32 = 0x10000000
)

var errNFTConflict = errors.New("代理流量计数表或标记与当前配置冲突")

type nftEntry struct {
	Binding
	Upload, Download uint64
}

// 同一启动周期内保留已撤下的订阅和设备, 为还在传输的旧连接继续记账.
// 停用时冻结并保存最后读数, 下次启动用这些值初始化内核计数器.
type nftState struct {
	Epoch     string
	Stopped   bool
	Installed int // 前 Installed 项已经过内核确认. 其余项可能尚待提交.
	Entries   []nftEntry
}

type nftMeter struct {
	ctx   context.Context
	file  string
	state nftState
}

func withNFT(ctx context.Context, dir string, action func(*nftMeter) error) error {
	unlock, err := nftLock(ctx, dir)
	if err != nil {
		return err
	}
	defer unlock()
	m := &nftMeter{ctx: ctx, file: filepath.Join(dir, "meter.json")}
	if err := m.load(); err != nil {
		return err
	}
	return action(m)
}

func Ensure(ctx context.Context, dir string, list []Binding) error {
	return withNFT(ctx, dir, func(m *nftMeter) error {
		if _, err := m.state.merge(list, false); err != nil {
			return err
		}
		return m.ensure()
	})
}

// Allocate 在同一把跨进程锁内分配和安装标记. 只有已经核对内核计数器的映射才能用于节点.
func Allocate(ctx context.Context, dir string, keys []Binding) (map[Key]uint32, error) {
	var marks map[Key]uint32
	err := withNFT(ctx, dir, func(m *nftMeter) error {
		var err error
		marks, err = m.state.merge(keys, true)
		if err != nil {
			return err
		}
		return m.ensure()
	})
	if err != nil {
		return nil, err
	}
	return marks, nil
}

func (s *nftState) reset() {
	// 外部重建防火墙可能连同本表一起清空. 用新代通知历史采样器重新建立基准.
	var token [12]byte
	rand.Read(token[:])
	s.Epoch = hex.EncodeToString(token[:])
	s.Stopped = true
	s.Installed = 0
	for i := range s.Entries {
		s.Entries[i].Upload = 0
		s.Entries[i].Download = 0
	}
}

func (m *nftMeter) ensure() error {
	if err := m.checkRoutes(); err != nil {
		return err
	}
	table, err := m.inspect()
	if err != nil {
		return err
	}
	if table == "" && !m.state.Stopped {
		m.state.reset()
	}
	script, err := m.state.batch(table)
	if err != nil {
		return err
	}
	// 首次改动 nft 前保留完整的 mark 归属. 中断后按内核已有链补齐剩余项.
	if err := m.save(); err != nil {
		return err
	}
	if script != "" {
		if err := m.apply(script); err != nil {
			return err
		}
		table, err = m.inspect()
		if err != nil {
			return err
		}
		if pending, err := m.state.batch(table); err != nil || pending != "" {
			return errNFTConflict
		}
	}
	if m.state.Stopped || m.state.Installed != len(m.state.Entries) {
		m.state.Stopped = false
		m.state.Installed = len(m.state.Entries)
		return m.save()
	}
	return nil
}

func Read(ctx context.Context, dir string) (Snapshot, error) {
	var snap Snapshot
	err := withNFT(ctx, dir, func(m *nftMeter) error {
		if m.state.Epoch == "" {
			return os.ErrNotExist
		}
		if !m.state.Stopped {
			table, err := m.inspect()
			if err != nil {
				return err
			}
			if err := m.state.readCounts(table); err != nil {
				return err
			}
		}
		snap.Epoch = m.state.Epoch
		for _, e := range m.state.Entries {
			snap.Counts = append(snap.Counts, Counter{e.Key, e.Name, e.Upload, e.Download})
		}
		return nil
	})
	if errors.Is(err, os.ErrNotExist) {
		err = os.ErrNotExist
	}
	return snap, err
}

func Stop(ctx context.Context, dir string) error {
	err := withNFT(ctx, dir, func(m *nftMeter) error {
		if m.state.Epoch == "" {
			return nil
		}
		table, err := m.inspect()
		if err != nil {
			return err
		}
		if table == "" {
			if !m.state.Stopped {
				m.state.reset()
				return m.save()
			}
			return nil
		}
		if err := m.state.readCounts(table); err != nil {
			return err
		}
		// 一次事务切断查表路径再读取, 避免读取与删表之间漏掉最后一批包.
		if err := m.apply("flush map " + nftTable + " dispatch\n"); err != nil {
			return err
		}
		table, err = m.inspect()
		if err != nil {
			return err
		}
		if err := m.state.readCounts(table); err != nil {
			return err
		}
		m.state.Stopped = true
		m.state.Installed = 0
		if err := m.save(); err != nil {
			return err
		}
		return m.apply("delete table " + nftTable + "\n")
	})
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}
