package rulesync

import (
	"context"
	"errors"
	"time"

	"capybara/internal/webdav"
)

func (j Job) readRemote(ctx context.Context, cfg webdav.Config, locked bool) ([]byte, string, error) {
	if locked {
		return cfg.ReadLocked(ctx, j.Resource())
	}
	return cfg.ReadResource(ctx, j.Resource())
}

func (j Job) upload(ctx context.Context, cfg webdav.Config, s *saved, rows []item, version string) error {
	body, err := j.encode(rows)
	if err != nil {
		return errFormat
	}
	// 在第一个远端写入前一起保存上传快照和本次锁标识, 断电后可分别确认内容和清理锁.
	s.Upload = rows
	return j.writeRemote(ctx, cfg, s, body, version)
}

func (j Job) writeRemote(ctx context.Context, cfg webdav.Config, s *saved, body []byte, version string) error {
	if s.LockMethod != "" {
		s.Owner = newRevision()
	}
	if err := j.save(*s); err != nil {
		return err
	}
	if s.LockMethod == "" {
		return cfg.WriteResource(ctx, j.Resource(), body, version)
	}
	err := cfg.WriteLocked(ctx, j.Resource(), s.LockMethod, s.Owner, body, version)
	// 写入超时或被取消时仍给清理单独的时间. 清理失败时保留同一标识供后台重试.
	if cleanupErr := j.cleanupWrite(context.WithoutCancel(ctx), cfg, s); cleanupErr != nil {
		return errors.Join(err, cleanupErr)
	}
	return err
}

func (j Job) cleanupWrite(ctx context.Context, cfg webdav.Config, s *saved) error {
	cleanup, stop := context.WithTimeout(ctx, 10*time.Second)
	defer stop()
	if err := cfg.CleanupWrite(cleanup, j.Resource(), s.LockMethod, s.Owner); err != nil {
		return err
	}
	s.Owner = ""
	return nil
}
