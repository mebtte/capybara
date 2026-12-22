package webdav

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"net/http"
	"time"
)

var (
	errConditions = errors.New("WebDAV 需要支持条件写入或保留已有目标的 MOVE 操作")
	errCleanup    = errors.New("清理 WebDAV 测试文件失败, 请检查删除权限")
)

func (c Config) Test(ctx context.Context) error {
	_, err := c.Probe(ctx)
	return err
}

// Probe 只操作随机命名的测试文件. 优先验证条件写入, 再实测能否通过 MOVE 独占写入.
func (c Config) Probe(ctx context.Context) (useMove bool, result error) {
	if ctx.Err() != nil {
		return false, errTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, 35*time.Second)
	defer cancel()
	name := "capybara-test-" + rand.Text() + ".json"
	first := []byte(`{"probe":"` + rand.Text() + `"}`)
	second := []byte(`{"probe":"` + rand.Text() + `"}`)
	createErr := c.put(ctx, name, first, "")
	if createErr != nil && createErr != errTimeout && createErr != errNetwork {
		return false, createErr
	}
	// 请求断开时也要清理已创建的文件, 使用独立短时限.
	defer func() {
		cleanup, stop := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer stop()
		// 首次 PUT 的响应可能在文件落盘后丢失. 此时只清理内容与本次随机值匹配的文件.
		if createErr != nil {
			if data, _, err := c.get(cleanup, name); err != nil || !bytes.Equal(data, first) {
				return
			}
		}
		if err := c.deleteFile(cleanup, name); err != nil {
			result = errors.Join(result, errCleanup)
		}
	}()
	if createErr != nil {
		return false, createErr
	}
	if err := c.probeConditions(ctx, name, first, second); err != errConditions {
		return false, err
	}
	if err := c.probeMove(ctx, name, first, second); err != nil {
		return false, err
	}
	return true, nil
}

func (c Config) probeConditions(ctx context.Context, name string, first, second []byte) error {
	data, tag, err := c.get(ctx, name)
	if err != nil {
		return err
	}
	if !bytes.Equal(data, first) {
		return errRead
	}
	if err := c.expectConflict(ctx, name, second, ""); err != nil {
		return err
	}
	if err := c.put(ctx, name, second, tag); err != nil {
		return err
	}
	data, updated, err := c.get(ctx, name)
	if err != nil {
		return err
	}
	if !bytes.Equal(data, second) {
		return errRead
	}
	if tag == updated {
		return errConditions
	}
	return c.expectConflict(ctx, name, first, tag)
}

func (c Config) probeMove(ctx context.Context, src string, first, second []byte) (result error) {
	dst := "capybara-test-" + rand.Text() + ".json"
	code, err := c.move(ctx, src, dst)
	if err == nil && (code < 200 || code >= 300) {
		return errConditions
	}
	defer func() {
		cleanup, stop := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer stop()
		if err := c.deleteFile(cleanup, dst); err != nil {
			result = errors.Join(result, errCleanup)
		}
	}()
	if err != nil {
		return err
	}
	if code != http.StatusCreated {
		return errConditions
	}
	// 按实际内容选择另一份随机值. 服务端可能忽略创建条件, 也可能只忽略覆盖条件.
	moved, _, err := c.get(ctx, dst)
	if err != nil {
		return err
	}
	other := first
	if bytes.Equal(moved, first) {
		other = second
	} else if !bytes.Equal(moved, second) {
		return errRead
	}
	if err := c.verifyFile(ctx, src, nil); err != nil {
		return err
	}
	if err := c.put(ctx, src, other, ""); err != nil {
		return err
	}
	code, err = c.move(ctx, src, dst)
	if err != nil {
		return err
	}
	// 123 云盘目标已存在时返回 500. 只有两份文件都完整保留才可使用这种写入方式.
	if code != http.StatusPreconditionFailed && code != http.StatusConflict && code != http.StatusInternalServerError {
		return errConditions
	}
	if err := c.verifyFile(ctx, src, other); err != nil {
		return err
	}
	return c.verifyFile(ctx, dst, moved)
}

func (c Config) expectConflict(ctx context.Context, name string, data []byte, tag string) error {
	switch err := c.put(ctx, name, data, tag); err {
	case nil:
		return errConditions
	case ErrChanged:
		return nil
	default:
		return err
	}
}
