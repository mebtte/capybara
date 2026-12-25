package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// 独立的版本号让程序在启动检查时识别结构不匹配的数据库.
const (
	legacySchemaVersion = 10
	schemaVersion       = 11
)

// Migration 将所有表结构变更保留在同一个写事务中. 在线更新时, 候选程序
// 可先检查监听和管理访问, 等程序文件切换并同步到磁盘后再提交数据库.
type Migration struct {
	db *sql.DB
	tx *sql.Tx
}

// Prepare 返回后由调用方 defer Close, 启动中断时 SQLite 会回滚未提交的迁移.
func Prepare(path string) (*Migration, error) {
	db, err := OpenPrivate(path)
	if err != nil {
		return nil, err
	}
	tx, err := db.Begin()
	if err != nil {
		db.Close()
		return nil, fmt.Errorf("initialize SQLite: %w", err)
	}
	m := &Migration{db: db, tx: tx}
	if err := migrate(tx); err != nil {
		m.Close()
		return nil, fmt.Errorf("initialize SQLite: %w", err)
	}
	return m, nil
}

func migrate(tx *sql.Tx) error {
	var version int
	if err := tx.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	// 只初始化空库. 已有数据库须使用兼容的结构版本.
	switch version {
	case 0:
		var populated bool
		if err := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE name NOT GLOB 'sqlite_*')").Scan(&populated); err != nil {
			return err
		}
		if populated {
			return errors.New("nonempty SQLite database has no schema version")
		}
		if _, err := tx.Exec(schema); err != nil {
			return err
		}
		if _, err := tx.Exec(fmt.Sprintf("PRAGMA user_version = %d", schemaVersion)); err != nil {
			return err
		}
	case legacySchemaVersion, schemaVersion:
		// 保留原库额外的表和版本号, 兼容程序回滚.
	default:
		return fmt.Errorf("unsupported schema version %d, expected %d or %d", version, legacySchemaVersion, schemaVersion)
	}
	// 新库和已有的 10/11 版库在启动事务内一并初始化连接历史, 设备别名和待恢复的清理任务.
	if _, err := tx.Exec(deviceHistorySchema + deviceAliasSchema + deviceCleanupSchema + deviceMeterSchema); err != nil {
		return err
	}
	if err := migrateTrafficArchive(tx); err != nil {
		return err
	}
	if _, err := tx.Exec(wanSchema + wifiTrafficSchema + proxyTrafficSchema + dnsHistorySchema + statusHistorySchema); err != nil {
		return err
	}
	// 只在待清理任务中记录设备代理的原版本, 代理配置由独立服务持有.
	var hasProxy bool
	if err := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM pragma_table_info('device_cleanups') WHERE name='proxy_revision')").Scan(&hasProxy); err != nil {
		return err
	}
	if !hasProxy {
		if _, err := tx.Exec("ALTER TABLE device_cleanups ADD COLUMN proxy_revision TEXT NOT NULL DEFAULT ''"); err != nil {
			return err
		}
	}
	_, err := settings(context.Background(), tx)
	return err
}

// Port 从启动事务读取端口, 包括新建数据库的默认值.
func (m *Migration) Port() (int, error) {
	return readPort(context.Background(), m.tx)
}

// Commit 成功后将连接的所有权转交给 Store.
func (m *Migration) Commit() (*Store, error) {
	if err := m.tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit SQLite migration: %w", err)
	}
	s := &Store{db: m.db, now: time.Now}
	m.db = nil
	return s, nil
}

func (m *Migration) Close() error {
	if m.db == nil {
		return nil
	}
	err := m.tx.Rollback()
	if errors.Is(err, sql.ErrTxDone) {
		err = nil
	}
	err = errors.Join(err, m.db.Close())
	m.db = nil
	return err
}
