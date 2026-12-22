// Package store 管理卡皮巴拉自己的设置, 会话和历史记录.
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"capybara/internal/layout"

	_ "modernc.org/sqlite"
)

const DefaultPath = layout.DataLink + "/capybara.db"

type Store struct {
	db       *sql.DB
	now      func() time.Time
	sessions sessionActivity
}

func Open(path string) (*Store, error) {
	m, err := Prepare(path)
	if err != nil {
		return nil, err
	}
	defer m.Close()
	return m.Commit()
}

// SQLite 的临时文件和主库共用已核对的真实私有目录.
func databasePath(root, path string) (string, error) {
	path, err := filepath.Abs(path)
	if err != nil || filepath.Dir(path) != filepath.Join(root, layout.DataLink) {
		return path, err
	}
	dir, err := layout.DataDir(root)
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, filepath.Base(path)), nil
}

// DatabasePath 让在线更新的快照和恢复记录也使用同一真实目录.
func DatabasePath(path string) (string, error) { return databasePath("/", path) }

// OpenPrivate 供主库和独立历史库共用私有目录校验及事务设置.
// 两个库分别初始化各自的表结构.
func OpenPrivate(path string) (*sql.DB, error) {
	path, err := DatabasePath(path)
	if err != nil {
		return nil, err
	}
	if err := prepareFile(path); err != nil {
		return nil, err
	}
	// 单连接串行写入. 命令行和服务进程共享文件时, 写事务在读配置前取得锁.
	dsn := url.URL{Scheme: "file", Path: path, RawQuery: "_pragma=busy_timeout(3000)&_pragma=synchronous(FULL)&_txlock=immediate"}
	db, err := sql.Open("sqlite", dsn.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	return db, nil
}

func (s *Store) Close() error {
	return errors.Join(s.flushSessions(context.Background()), s.db.Close())
}

func prepareFile(path string) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	// 目录同时保护 SQLite 的临时日志. 避免对用户提供的共享目录改权限.
	if !info.IsDir() || info.Mode().Perm()&0077 != 0 || info.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) {
		return fmt.Errorf("database requires an owner-only directory (0700): %s", dir)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	stat, err := f.Stat()
	if err != nil {
		return err
	}
	sys := stat.Sys().(*syscall.Stat_t)
	if !stat.Mode().IsRegular() || sys.Nlink != 1 || sys.Uid != uint32(os.Geteuid()) {
		return errors.New("unsafe database file")
	}
	if stat.Mode().Perm() != 0600 {
		return f.Chmod(0600)
	}
	return nil
}

// 所有表和索引在同一个事务中初始化. 会话保存登录时的闲置超时, 由数据库计算到期时间.
const schema = `
CREATE TABLE settings (
  id INTEGER PRIMARY KEY CHECK (id = 1),
  session_ttl_seconds INTEGER NOT NULL CHECK (session_ttl_seconds BETWEEN 60 AND 259200),
  port INTEGER NOT NULL CHECK (port BETWEEN 1 AND 65535)
) STRICT;
INSERT INTO settings VALUES(1,259200,8080);
CREATE TABLE sessions (
  id_hash BLOB PRIMARY KEY CHECK(length(id_hash) = 32),
  account_tag BLOB NOT NULL CHECK(length(account_tag) = 32),
  last_access_at INTEGER NOT NULL,
  idle_seconds INTEGER NOT NULL CHECK (idle_seconds BETWEEN 60 AND 259200),
  expires_at INTEGER GENERATED ALWAYS AS (last_access_at + idle_seconds) VIRTUAL
) STRICT, WITHOUT ROWID;
CREATE INDEX sessions_expiry ON sessions(expires_at);
` + powerSchema + trafficResetSchema + trafficArchiveSchema
