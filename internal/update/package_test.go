package update

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"io"
	"os"
	"path/filepath"
	"testing"
)

// 发布前用在线更新器读取实际产物, 核对平台包名, 文件布局和解包内容.
func TestBuildPackage(t *testing.T) {
	root := os.Getenv("CAPYBARA_BUILD_DIR")
	if root == "" {
		t.Skip("requires make build")
	}
	name := "capybara-linux-arm64.tar.gz"
	if version := os.Getenv("VITE_CAPYBARA_VERSION"); version != "" {
		name = assetName(version)
	}
	compressed, err := os.Open(filepath.Join(root, name))
	if err != nil {
		t.Fatal(err)
	}
	defer compressed.Close()
	// 手动解压会沿用归档里的属主和权限. 单独读取包头, 让在线更新器仍从头校验整个包.
	gz, err := gzip.NewReader(io.NewSectionReader(compressed, 0, maxBinary))
	if err != nil {
		t.Fatal(err)
	}
	defer gz.Close()
	entry, err := tar.NewReader(gz).Next()
	if err != nil {
		t.Fatal(err)
	}
	if entry.Uid != 0 || entry.Gid != 0 || entry.Uname != "root" || entry.Gname != "root" || entry.Mode != 0755 {
		t.Fatalf("expected root:root (0:0) 0755, got %s:%s (%d:%d) %#o",
			entry.Uname, entry.Gname, entry.Uid, entry.Gid, entry.Mode)
	}

	before, after := sha256.New(), sha256.New()
	if err := unpack(compressed, writeTo(after)); err != nil {
		t.Fatal(err)
	}
	binary, err := os.Open(filepath.Join(root, "linux-arm64", "capybara"))
	if err != nil {
		t.Fatal(err)
	}
	defer binary.Close()
	if _, err := io.Copy(before, binary); err != nil || !bytes.Equal(before.Sum(nil), after.Sum(nil)) {
		t.Fatal("release differs from executable", err)
	}
}
