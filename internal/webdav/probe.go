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
	errConditions = errors.New("WebDAV 需要支持条件写入, 或支持通过 MOVE 或 COPY 独占创建文件")
	errCleanup    = errors.New("清理 WebDAV 测试文件失败, 请检查删除权限")
)

func (c Config) Test(ctx context.Context) error {
	_, err := c.Probe(ctx)
	return err
}

// Probe 只操作随机命名的测试文件. 优先验证条件写入, 再依次实测 MOVE 和 COPY.
func (c Config) Probe(ctx context.Context) (LockMethod, error) {
	if ctx.Err() != nil {
		return "", errTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, 35*time.Second)
	defer cancel()
	first := []byte(`{"probe":"` + rand.Text() + `"}`)
	second := []byte(`{"probe":"` + rand.Text() + `"}`)
	var method LockMethod
	err := c.withProbeFile(ctx, first, func(name string) error {
		if err := c.probeConditions(ctx, name, first, second); err != errConditions {
			return err
		}
		method = LockMove
		return c.probeLock(ctx, method, name, first, second)
	})
	if err == errConditions {
		// MOVE 可能已移走原文件, 下载节点仍有旧缓存. COPY 使用独立的随机源文件.
		method = LockCopy
		err = c.withProbeFile(ctx, first, func(name string) error {
			return c.probeLock(ctx, method, name, first, second)
		})
	}
	if err != nil {
		return "", err
	}
	return method, nil
}

func (c Config) withProbeFile(ctx context.Context, first []byte, probe func(string) error) (result error) {
	name := "capybara-test-" + rand.Text() + ".json"
	createErr := c.put(ctx, name, first, "")
	if createErr != nil && createErr != errTimeout && createErr != errNetwork {
		return createErr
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
		return createErr
	}
	return probe(name)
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

func (c Config) probeLock(ctx context.Context, method LockMethod, src string, first, second []byte) (result error) {
	dst := "capybara-test-" + rand.Text() + ".json"
	code, err := c.placeLock(ctx, method, src, dst)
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
	if !method.created(code) {
		return errConditions
	}
	// 按实际内容选择另一份随机值. 服务端可能忽略创建条件, 也可能只忽略覆盖条件.
	original, _, err := c.get(ctx, dst)
	if err != nil {
		return err
	}
	other := first
	if bytes.Equal(original, first) {
		other = second
	} else if !bytes.Equal(original, second) {
		return errRead
	}
	// MOVE 应移走源文件, COPY 应保留原内容. 第二次提交不同的值才能识别静默覆盖.
	var tag string
	if method == LockCopy {
		names, err := c.listMarkers(ctx, "capybara-test-")
		if err != nil {
			return err
		}
		if !names[src] || !names[dst] {
			return errListing
		}
		data, etag, err := c.get(ctx, src)
		if err != nil {
			return err
		}
		if !bytes.Equal(data, original) {
			return errRead
		}
		tag = etag
	} else if err := c.verifyFile(ctx, src, nil); err != nil {
		return err
	}
	if err := c.put(ctx, src, other, tag); err != nil {
		return err
	}
	code, err = c.placeLock(ctx, method, src, dst)
	if err != nil {
		return err
	}
	// 123 云盘 MOVE 到已有目标时返回 500. 还需确认两份文件都完整保留.
	if code != http.StatusPreconditionFailed && code != http.StatusConflict && !(method == LockMove && code == http.StatusInternalServerError) {
		return errConditions
	}
	if err := c.verifyFile(ctx, src, other); err != nil {
		return err
	}
	return c.verifyFile(ctx, dst, original)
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
