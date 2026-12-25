package store

import (
	"context"
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"
)

// 别名按 MAC 独立保存, 也适用于只有配置的离线设备. 清空时删除该行.
const deviceAliasSchema = `
CREATE TABLE IF NOT EXISTS device_aliases (
  mac TEXT PRIMARY KEY CHECK (length(mac) = 17 AND mac = lower(mac)),
  alias TEXT NOT NULL CHECK (length(alias) BETWEEN 1 AND 64)
) STRICT, WITHOUT ROWID;
`

var (
	ErrInvalidDeviceAlias = errors.New("invalid device alias")
	ErrDeviceAliasChanged = errors.New("device alias changed")
	ErrDeviceAliasPending = errors.New("device cleanup pending")
)

// ValidDeviceAlias 校验前端去除首尾空白后的单行文本. 空字符串表示清除别名.
func ValidDeviceAlias(alias string) bool {
	return utf8.ValidString(alias) && utf8.RuneCountInString(alias) <= 64 &&
		strings.TrimSpace(alias) == alias && strings.Trim(alias, "\ufeff") == alias &&
		strings.IndexFunc(alias, unicode.IsControl) < 0 && !strings.ContainsAny(alias, "\u2028\u2029")
}

func (s *Store) DeviceAliases(ctx context.Context) (map[string]string, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT mac,alias FROM device_aliases")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	aliases := make(map[string]string)
	for rows.Next() {
		var mac, alias string
		if err := rows.Scan(&mac, &alias); err != nil {
			return nil, err
		}
		if !validDeviceMAC(mac) || alias == "" || !ValidDeviceAlias(alias) {
			return nil, ErrInvalidDeviceAlias
		}
		aliases[mac] = alias
	}
	return aliases, rows.Err()
}

// SetDeviceAlias 在同一个写事务中核对目标 MAC 的清理任务与原别名. 冲突时返回最新值供再次确认.
func (s *Store) SetDeviceAlias(ctx context.Context, mac, expected, alias string) (string, error) {
	if !validDeviceMAC(mac) || !ValidDeviceAlias(expected) || !ValidDeviceAlias(alias) {
		return "", ErrInvalidDeviceAlias
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	var pending bool
	var current string
	err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM device_cleanups WHERE mac=?1),
		coalesce((SELECT alias FROM device_aliases WHERE mac=?1),'')`, mac).Scan(&pending, &current)
	if err != nil {
		return "", err
	}
	if pending {
		return "", ErrDeviceAliasPending
	}
	if current != expected {
		return current, ErrDeviceAliasChanged
	}
	if current == alias {
		return current, nil
	}
	if alias == "" {
		_, err = tx.ExecContext(ctx, "DELETE FROM device_aliases WHERE mac=?", mac)
	} else {
		_, err = tx.ExecContext(ctx, `INSERT INTO device_aliases(mac,alias) VALUES(?,?)
			ON CONFLICT(mac) DO UPDATE SET alias=excluded.alias`, mac, alias)
	}
	if err != nil {
		return "", err
	}
	if err := tx.Commit(); err != nil {
		return "", err
	}
	return alias, nil
}

// ProxyDeviceLabels 返回别名与历史名称. 读取到当前设备名时, 只覆盖自动名称.
func (s *Store) ProxyDeviceLabels(ctx context.Context, oldest string) (map[string]ProxyTrafficLabel, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT mac,alias,'',1 FROM device_aliases
		UNION ALL SELECT mac,hostname,'',0 FROM device_history
		WHERE hostname<>'' AND mac NOT IN (SELECT mac FROM device_aliases)
		UNION ALL SELECT mac,name,day,0 FROM proxy_traffic_forgotten
		WHERE day>=? AND mac NOT IN (SELECT mac FROM device_aliases)`, oldest)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	names := make(map[string]ProxyTrafficLabel)
	for rows.Next() {
		var mac string
		var label ProxyTrafficLabel
		if err := rows.Scan(&mac, &label.Name, &label.Deleted, &label.IsAlias); err != nil {
			return nil, err
		}
		names[mac] = label
	}
	return names, rows.Err()
}
