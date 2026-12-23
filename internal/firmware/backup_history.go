package firmware

import (
	"archive/tar"
	"context"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"

	"capybara/internal/layout"
)

type historyFiles map[string]os.FileInfo

var schemaBackup = regexp.MustCompile(`^before-schema[0-9]+\.[a-zA-Z0-9]+$`)

// 追加任务和同步配置, 旧版程序备份和按日期保存的流量文件. 其他文件沿用原生备份清单.
func backupHistory(root string) (historyFiles, error) {
	data, err := layout.DataDir(root)
	if err != nil {
		return nil, err
	}
	if !privateDir(data) {
		return nil, os.ErrPermission
	}
	children, err := os.ReadDir(data)
	if err != nil {
		return nil, err
	}
	base := layout.DataLink
	if data == filepath.Join(root, layout.Data) {
		base = layout.Data
	}
	dirs := []string{"/etc/nlbwmon-data", "/etc/nlbwmon-daily"}
	for _, child := range children {
		if schemaBackup.MatchString(child.Name()) {
			dirs = append(dirs, filepath.Join(base, child.Name()))
		}
	}
	files := historyFiles{}
	if err := files.includeSync(root, base); err != nil {
		return nil, err
	}
	if err := files.includeTasks(root, base); err != nil {
		return nil, err
	}
	for _, name := range dirs {
		dir := filepath.Join(root, name)
		info, err := os.Lstat(dir)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil || !privateDir(dir) {
			return nil, os.ErrPermission
		}
		files[name] = info
		children, err := os.ReadDir(dir)
		if err != nil {
			return nil, err
		}
		for _, child := range children {
			file := child.Name()
			if filepath.Dir(name) == base {
				if file != "capybara" && file != "capybara.db" {
					continue
				}
			} else {
				date, ok := strings.CutSuffix(strings.TrimSuffix(file, ".gz"), ".db")
				if _, err := time.Parse("20060102", date); !ok || err != nil {
					continue
				}
			}
			info, err := child.Info()
			if err != nil || !info.Mode().IsRegular() || info.Mode()&^0640 != 0 && !(file == "capybara" && info.Mode() == 0755) {
				return nil, os.ErrPermission
			}
			files[filepath.Join(name, file)] = info
		}
	}
	return files, nil
}

// 管理员的备份清单可能写的是数据目录的链接, 归档时统一使用实际位置.
func (files historyFiles) contains(name string) bool {
	if name == proxyDir && files[proxyConfig] != nil || name == dnsDir && (files[dnsConfig] != nil || files[dnsDir+"/enhanced"] != nil) {
		return true
	}
	if strings.HasPrefix(name, layout.DataLink+"/") && files[layout.Data+name[len(layout.DataLink):]] != nil {
		return true
	}
	return files[name] != nil
}

func (files historyFiles) write(ctx context.Context, dst *tar.Writer, root string) error {
	for _, name := range slices.Sorted(maps.Keys(files)) {
		if err := ctx.Err(); err != nil {
			return err
		}
		info := files[name]
		full := filepath.Join(root, name)
		if info.IsDir() {
			if err := dst.WriteHeader(&tar.Header{Name: name[1:] + "/", Typeflag: tar.TypeDir, Mode: 0700}); err != nil {
				return err
			}
		} else {
			f, err := os.OpenFile(full, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
			if err != nil {
				return err
			}
			err = backupFile(dst, f, name, info.Mode())
			f.Close()
			if err != nil {
				return err
			}
		}
		// 统计服务可能独立轮转文件. 发现替换或写入时从头重试整份备份.
		after, err := os.Lstat(full)
		if err != nil || !os.SameFile(info, after) || info.Size() != after.Size() || !info.ModTime().Equal(after.ModTime()) {
			return os.ErrInvalid
		}
	}
	return nil
}
