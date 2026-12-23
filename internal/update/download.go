package update

import (
	"archive/tar"
	"bufio"
	"bytes"
	"cmp"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"time"
)

// 只有经校验的 tar 头给出了实际程序大小, 此时再检查存储并创建目标文件.
type openPayload func(size int64) (io.Writer, error)

// Download 用检查时选定的标签构造地址. 下载进度和 SHA-256 均按压缩包计量.
func (c *Client) Download(ctx context.Context, r Release, open openPayload, progress func(int64)) error {
	if _, ok := parseVersion(r.Version); !ok || r.Size <= 0 || r.Size > maxBinary {
		return ErrInvalidRelease
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	target := "https://" + releaseHost + "/mebtte/capybara/releases/download/" + r.Version + "/" + assetName(r.Version)
	res, err := c.get(ctx, target)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.ContentLength >= 0 && res.ContentLength != r.Size {
		return ErrVerification
	}
	hash := sha256.New()
	raw := &packageReader{source: io.LimitReader(res.Body, r.Size+1), progress: progress, limit: r.Size}
	err = unpack(io.TeeReader(raw, hash), open)
	if raw.failed {
		return cmp.Or(ctx.Err(), ErrNetwork)
	}
	if errors.Is(err, ErrStorage) {
		return err
	}
	if err != nil || raw.received != r.Size || !bytes.Equal(hash.Sum(nil), r.digest[:]) {
		return ErrVerification
	}
	return nil
}

type packageReader struct {
	source          io.Reader
	progress        func(int64)
	received, limit int64
	failed          bool
}

func (r *packageReader) Read(p []byte) (int, error) {
	n, err := r.source.Read(p)
	if err != nil && err != io.EOF {
		r.failed = true
	}
	r.received += int64(n)
	if r.received > r.limit {
		return 0, ErrVerification
	}
	if n > 0 && r.progress != nil {
		r.progress(r.received)
	}
	return n, err
}

type programWriter struct{ dst io.Writer }

func (w programWriter) Write(data []byte) (int, error) {
	n, err := w.dst.Write(data)
	if err != nil || n != len(data) {
		return n, ErrStorage
	}
	return n, nil
}

// 只提取根目录下的单个普通文件. 归档路径和权限均由服务端控制.
func unpack(source io.Reader, open openPayload) error {
	buf := bufio.NewReader(source)
	gz, err := gzip.NewReader(buf)
	if err != nil {
		return ErrVerification
	}
	defer gz.Close()
	gz.Multistream(false)
	const padding = 64 << 10
	decoded := &io.LimitedReader{R: gz, N: maxBinary + padding}
	archive := tar.NewReader(decoded)
	entry, err := archive.Next()
	if err != nil || entry.Typeflag != tar.TypeReg || entry.Name != "capybara" || entry.Linkname != "" ||
		entry.Size <= 0 || entry.Size > maxBinary {
		return ErrVerification
	}
	dst, err := open(entry.Size)
	if err != nil {
		return err
	}
	if n, err := io.Copy(programWriter{dst}, archive); err != nil || n != entry.Size {
		return cmp.Or(err, ErrVerification)
	}
	if _, err := archive.Next(); err != io.EOF {
		return ErrVerification
	}
	// 读完 tar 的补零和 gzip 校验尾部, 同时拒绝拼接的第二个压缩流.
	tail, err := io.ReadAll(io.LimitReader(decoded, padding+1))
	if err != nil || decoded.N == 0 || len(tail) > padding || len(bytes.Trim(tail, "\x00")) != 0 {
		return ErrVerification
	}
	if _, err := buf.ReadByte(); err != io.EOF {
		return ErrVerification
	}
	return nil
}
