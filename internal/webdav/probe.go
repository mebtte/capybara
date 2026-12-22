package webdav

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"net/http"
	"time"
)

var errConditions = errors.New("WebDAV 需要支持 If-Match 和 If-None-Match 条件写入")

// Test 只操作随机命名的临时文件. 分别验证创建和覆盖, 包括服务端确实拒绝过期写入.
func (c Config) Test(ctx context.Context) (result error) {
	if ctx.Err() != nil {
		return errTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	name := "capybara-test-" + rand.Text() + ".json"
	first := []byte(`{"probe":"` + rand.Text() + `"}`)
	second := []byte(`{"probe":"` + rand.Text() + `"}`)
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
		resp, err := c.request(cleanup, http.MethodDelete, name, nil, "")
		if err != nil {
			result = errors.Join(result, errors.New("清理 WebDAV 测试文件失败, 请检查删除权限"))
			return
		}
		resp.Body.Close()
	}()
	if createErr != nil {
		return createErr
	}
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
		return errETag
	}
	return c.expectConflict(ctx, name, first, tag)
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
