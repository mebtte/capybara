package update

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sync"
)

const (
	stagingPrefix  = ".capybara-update-"
	downloadPrefix = stagingPrefix + "v2-"
)

var errInstall = errors.New("update: service installation unavailable")

// Program 由单个更新任务管理. 下载与切换分开, 只有显式确认后才通知主进程收尾.
type Program struct {
	client      *Client
	installMu   sync.RWMutex
	path        string
	database    string
	probeVolume func(string) (volume, error)
	staged      string
	files       cleanupPair
	release     Release
	payload     [sha256.Size]byte
	restart     chan struct{}
}

func NewProgram(database string) *Program {
	return &Program{
		client: NewClient(), path: installedPath(), database: database,
		probeVolume: readVolume, restart: make(chan struct{}),
	}
}

func (p *Program) Supported() bool {
	return runtime.GOOS == "linux" && runtime.GOARCH == "arm64" && p.supported("/")
}

func (p *Program) supported(root string) bool {
	// 状态查询可与后台迁移同时执行. 更新任务与迁移本身由服务层互斥.
	p.installMu.RLock()
	defer p.installMu.RUnlock()
	return p.path != "" && p.path == runningInstallation(root)
}

func running(path string) bool {
	return runningAt("/", path)
}

func runningAt(root, path string) bool {
	file, err := os.Lstat(path)
	if err != nil || !owned(file) || file.Mode().Perm()&0022 != 0 {
		return false
	}
	self, err := os.Stat(filepath.Join(root, "/proc/self/exe"))
	return err == nil && os.SameFile(file, self)
}

func (p *Program) Discard() error {
	if p.staged != "" {
		// 清理失败时保留路径, 以便下次检查更新时重试.
		if err := p.files.cleanup(); err != nil {
			return errors.Join(ErrStorage, err)
		}
		p.staged = ""
		p.files = cleanupPair{}
	}
	return nil
}

func (p *Program) Latest(ctx context.Context) (Release, error) {
	if err := p.Discard(); err != nil {
		return Release{}, err
	}
	return p.client.Latest(ctx)
}

func (p *Program) Download(ctx context.Context, r Release, progress func(int64)) error {
	if !p.Supported() {
		return errInstall
	}
	return p.stage(ctx, r, progress)
}

func (p *Program) stage(ctx context.Context, r Release, progress func(int64)) error {
	if err := p.Discard(); err != nil {
		return err
	}
	// Release 摘要对应整个压缩包. 另行保留解出程序的摘要供重启时核对.
	var file *os.File
	var binarySize int64
	hash := sha256.New()
	err := p.client.Download(ctx, r, func(size int64) (io.Writer, error) {
		binarySize = size
		if err := p.checkSpace(size); err != nil {
			return nil, err
		}
		// 与当前程序同目录, 保证新服务就绪后可以原子替换. 校验完成前文件保持 0600.
		var err error
		file, err = os.CreateTemp(filepath.Dir(p.path), downloadPrefix+"*")
		if err != nil {
			return nil, p.writeFailure(size)
		}
		// 先记录打开的文件, 确认登记已落盘后才写入下载内容.
		p.staged = file.Name()
		p.files.candidate, err = trackOpen(file, "")
		if err != nil || p.files.save(p.database+filepath.Base(p.staged)+ownerSuffix) != nil {
			return nil, ErrStorage
		}
		return io.MultiWriter(file, hash), nil
	}, progress)
	if file == nil {
		return err
	}
	if err == nil {
		copy(p.payload[:], hash.Sum(nil))
		err = p.sealDownload(file)
	}
	if closeErr := file.Close(); err == nil && closeErr != nil {
		err = ErrStorage
	}
	// 慢速下载期间可能有其他系统写入. 文件同步后再次确认还留有快照和运行空间.
	if err == nil {
		err = p.checkSpace(0)
	}
	if err != nil {
		if discardErr := p.Discard(); discardErr != nil {
			return discardErr
		}
		if err == ErrStorage {
			return p.writeFailure(binarySize)
		}
		return err
	}
	p.release = r
	return nil
}

// 先同步文件并登记完整摘要, 再赋予执行权限. 恢复时可核对权限切换前后的文件.
func (p *Program) sealDownload(file *os.File) error {
	candidate, err := trackOpen(file, hex.EncodeToString(p.payload[:]))
	if err != nil || candidate.id.Mode != 0600 || candidate.check() != nil || file.Sync() != nil {
		return ErrStorage
	}
	p.files.candidate = candidate
	if p.files.save(p.files.receipt.path) != nil || file.Chmod(0755) != nil {
		return ErrStorage
	}
	p.files.candidate.id.Mode = 0755
	// 数据库和程序可能位于不同分区. 建立快照前先持久化候选文件名.
	if file.Sync() != nil || syncParent(p.staged) != nil || p.files.candidate.check() != nil {
		return ErrStorage
	}
	return nil
}

// 即使下载后等待了很久, 重启前仍要重新验证本地内容, 以及目标系统能否执行这个版本.
func (p *Program) verify(ctx context.Context, r Release) error {
	if r != p.release || p.staged == "" || p.files.candidate.id.Mode != 0755 ||
		p.files.candidate.id.Digest != hex.EncodeToString(p.payload[:]) || p.files.receipt.verify() != nil {
		return ErrVerification
	}
	tag, err := p.files.candidate.version(ctx)
	if err != nil || tag != r.Version {
		return ErrVerification
	}
	return nil
}

func (p *Program) Restart(ctx context.Context, r Release) error {
	if !p.Supported() {
		return errInstall
	}
	return p.confirm(ctx, r)
}

// 检查通过后才通知主进程停止 HTTP. 确认前其他任务可能已占用下载时可用的空间.
func (p *Program) confirm(ctx context.Context, r Release) error {
	err := p.verify(ctx, r)
	if err == nil {
		err = p.checkSpace(0)
	}
	if err != nil {
		return errors.Join(err, p.Discard())
	}
	close(p.restart)
	return nil
}

func (p *Program) Restarting() <-chan struct{} { return p.restart }
