package openwrt

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
)

// /var/run 中的记录只描述本次开机期间的操作. 服务重启可以接续, 路由器重新开机由系统按自启设置启动 cron.
type timezoneChange struct {
	Before zoneSetting `json:"before"`
	After  zoneSetting `json:"after"`
}

type timezoneRecord struct {
	Change  *timezoneChange `json:"change"`
	Running bool            `json:"running"`
	Enabled bool            `json:"enabled"`
}

const maxTimezoneRecord = 16 << 10

func (c *Client) saveTimezoneRecord(r timezoneRecord) error {
	data, err := json.Marshal(r)
	if err != nil || len(data) > maxTimezoneRecord {
		return errResponse
	}
	// 私有临时文件同步后原子发布, 保留其它操作已写入的记录.
	return installManagedFile(c.timezoneRecoveryPath, string(data))
}

func (c *Client) timezoneRecord() (*timezoneRecord, error) {
	var r timezoneRecord
	_, err := readManagedFile(c.timezoneRecoveryPath, inspectPrivateRecord, maxTimezoneRecord, func(raw []byte) bool {
		if json.Unmarshal(raw, &r) != nil || r.Change == nil && !r.Running {
			return false
		}
		want, err := json.Marshal(r)
		return err == nil && bytes.Equal(raw, want)
	})
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &r, nil
}

func (c *Client) finishTimezone() error {
	if err := os.Remove(c.timezoneRecoveryPath); err != nil {
		return ErrTimezonePending
	}
	return nil
}
