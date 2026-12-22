package update

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

const pendingSuffix = ".pending"

var candidateName = regexp.MustCompile("^" + regexp.QuoteMeta(downloadPrefix) + "[0-9]{1,10}$").MatchString

// IsRecoveryRecord 供整目录迁移使用. 兼顾同一目录内的自定义数据库,
// 按更新恢复使用的候选名识别记录, 保留文件名相似的其它文件.
func IsRecoveryRecord(filename string) bool {
	stem, ok := strings.CutSuffix(filename, ownerSuffix)
	i := strings.LastIndex(stem, downloadPrefix)
	return ok && i > 0 && candidateName(stem[i:])
}

func absent(path string) bool {
	_, err := os.Lstat(path)
	return os.IsNotExist(err)
}

type Recovery struct {
	pending           []recoveryItem
	Resumed, Reverted bool
}

type recoveryItem struct {
	database, target, name string
	pair                   cleanupPair
}

// 正式程序持有实例锁. 清理依据来自下载和写快照时持久化的身份, 文件名仅用于查找记录.
func Recover(database string) (*Recovery, error) {
	target := installedPath()
	if !running(target) {
		return nil, nil
	}
	return recoverAt(database, target)
}

func recoverAt(database, target string) (*Recovery, error) {
	if err := syncParent(target); err != nil {
		return nil, err
	}
	r := new(Recovery)
	entries, err := os.ReadDir(filepath.Dir(database))
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	for _, entry := range entries {
		name, ok := strings.CutPrefix(entry.Name(), filepath.Base(database))
		if !ok {
			continue
		}
		name, ok = strings.CutSuffix(name, ownerSuffix)
		if !ok || !candidateName(name) {
			continue
		}
		item := recoveryItem{database: database, target: target, name: name}
		p, err := loadPair(database, target, name)
		if err == nil {
			item.pair = p
			// 已切换时固定路径应当恰好是原候选文件. 缺少临时文件本身不能证明成功.
			if p.marker.path != "" && p.marker.verify() == nil {
				fixed := cleanupFile{target, p.candidate.id}
				switch {
				case p.candidate.verify() == nil:
					r.Reverted = true
				case strings.HasSuffix(p.marker.path, pendingSuffix) && absent(p.candidate.path) && fixed.verify() == nil:
					r.Resumed = true
				}
			}
		}
		r.pending = append(r.pending, item)
	}
	return r, nil
}

func (item *recoveryItem) cleanup() error {
	// 临时读取失败或记录损坏时, 保留原名称供重新核对. 已成功读取的记录始终沿用第一次的身份.
	if item.pair.receipt.path == "" {
		pair, err := loadPair(item.database, item.target, item.name)
		if err != nil {
			if os.IsNotExist(err) {
				_, err = os.Stat(filepath.Dir(item.database))
			}
			return err
		}
		item.pair = pair
	}
	return item.pair.cleanup()
}

// 持有实例锁并提交数据库后串行调用. 每轮只保留失败项, 临时故障优先于人工冲突.
func (r *Recovery) Finish(t *Trial) error {
	if t != nil {
		return t.cleanup()
	}
	if r == nil {
		return nil
	}
	var result error
	left := r.pending[:0]
	for _, item := range r.pending {
		if err := item.cleanup(); err != nil {
			left = append(left, item)
			if result == nil || errors.Is(result, ErrCleanupConflict) {
				result = err
			}
		}
	}
	clear(r.pending[len(left):])
	r.pending = left
	return result
}
