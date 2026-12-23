package store

import (
	"context"
	"encoding/binary"
	"maps"
	"time"
)

// 基准, 日增量和单台设备的重置在同一事务内提交. 提交前中断可直接重读累计计数.
func (s *Store) UpdateDeviceMeter(ctx context.Context, oldest, resetMAC string, reset TrafficReset, advance func(*DeviceMeterHistory) bool) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	h, err := readDeviceMeter(ctx, tx, "", "")
	if err != nil {
		return err
	}
	old, days := maps.Clone(h.Counts), maps.Clone(h.Incomplete)
	if !advance(&h) {
		if resetMAC != "" {
			return ErrTrafficArchiveConflict
		}
		return nil
	}
	for _, query := range []string{
		"DELETE FROM device_meter_days WHERE day<?",
		"DELETE FROM device_meter_counts WHERE day>'' AND day<?",
	} {
		if _, err := tx.ExecContext(ctx, query, oldest); err != nil {
			return err
		}
	}
	for day, gap := range h.Incomplete {
		if before, ok := days[day]; day < oldest || ok && before == gap {
			continue
		}
		if _, err := tx.ExecContext(ctx, "INSERT OR REPLACE INTO device_meter_days VALUES(?,?)", day, gap); err != nil {
			return err
		}
	}
	for k := range old {
		if _, ok := h.Counts[k]; !ok && k.Day == "" {
			if _, err := tx.ExecContext(ctx, "DELETE FROM device_meter_counts WHERE day='' AND mac=?", k.MAC); err != nil {
				return err
			}
		}
	}
	stmt, err := tx.PrepareContext(ctx, "INSERT OR REPLACE INTO device_meter_counts VALUES(?,?,?)")
	if err != nil {
		return err
	}
	defer stmt.Close()
	for k, v := range h.Counts {
		if k.Day != "" && k.Day < oldest || old[k] == v {
			continue
		}
		if !validDeviceMAC(k.MAC) {
			return errTrafficArchive
		}
		b := make([]byte, 0, 48)
		for _, n := range [...]uint64{v.Internet.Upload, v.Internet.Download, v.LAN.Upload, v.LAN.Download, v.Legacy.Upload, v.Legacy.Download} {
			b = binary.BigEndian.AppendUint64(b, n)
		}
		if _, err := stmt.ExecContext(ctx, k.Day, k.MAC, b); err != nil {
			return err
		}
	}
	if resetMAC != "" {
		if !validDeviceMAC(resetMAC) || !reset.valid() || reset.Pending {
			return errTrafficReset
		}
		if err := setTrafficReset(ctx, tx, resetMAC, reset); err != nil {
			return err
		}
	}
	_, err = tx.ExecContext(ctx, "INSERT OR REPLACE INTO device_meter VALUES(1,?,?,?)", h.Started.Format(time.RFC3339Nano), h.Observed.Format(time.RFC3339Nano), h.Epoch)
	if err != nil {
		return err
	}
	return tx.Commit()
}
