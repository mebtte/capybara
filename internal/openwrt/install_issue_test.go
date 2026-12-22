package openwrt

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"capybara/internal/layout"
)

func TestMigrationProblem(t *testing.T) {
	for _, tc := range []struct {
		cause error
		want  string
	}{
		{syscall.EXDEV, "migration_filesystem"},
		{layout.ErrExchangeUnsupported, "migration_exchange"},
		{syscall.EINVAL, "migration_program"},
		{syscall.EIO, ""},
		{syscall.ENOSPC, ""},
	} {
		err := migrationError(installCheck("migration_program", layout.Bin, fmt.Errorf("internal path: %w", tc.cause)))
		if !errors.Is(err, tc.cause) {
			t.Fatal(err)
		}
		issue := MigrationProblem(errors.Join(err, errors.New("other error")))
		if tc.want == "" {
			if issue != nil {
				t.Fatal("temporary failure", issue)
			}
		} else if issue == nil || issue.Reason != tc.want || issue.Path != layout.Bin {
			t.Fatal(tc.cause, issue)
		}
	}
}

func TestMigrateAfterRecheck(t *testing.T) {
	s, source := legacyService(t)
	dir := filepath.Join(s.root, layout.DataLink)
	// 整个目录会一起移动. 其它数据库的有效更新记录也要等原服务先处理.
	receipt := filepath.Join(dir, "custom.db.capybara-update-v2-42.owner")
	if err := os.WriteFile(receipt, []byte("pending"), 0600); err != nil {
		t.Fatal(err)
	}
	if issue := MigrationProblem(s.migrate(t.Context(), source, testInit)); issue == nil || issue.Reason != "migration_update" {
		t.Fatal(issue)
	}
	// 管理员移走登记文件并更改脚本后, 下一次核对以当前文件为准.
	backup := "backup.capybara-update-test.owner"
	if err := os.Rename(receipt, filepath.Join(dir, backup)); err != nil {
		t.Fatal(err)
	}
	custom := strings.Replace(testInit, "START=95", "START=97", 1)
	if err := os.WriteFile(s.init, []byte(custom), 0755); err != nil {
		t.Fatal(err)
	}
	if issue := MigrationProblem(s.migrate(t.Context(), source, testInit)); issue == nil || issue.Reason != "migration_script_content" {
		t.Fatal(issue)
	}
	if b, err := os.ReadFile(s.init); err != nil || string(b) != custom {
		t.Fatal("changed custom script", err)
	}
	if err := os.WriteFile(s.init, []byte(testInit), 0755); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := s.migrate(t.Context(), source, testInit); err != nil {
			t.Fatal(err)
		}
		for name, want := range map[string]string{"capybara.db": "existing", backup: "pending"} {
			if b, err := os.ReadFile(filepath.Join(s.root, layout.Data, name)); err != nil || string(b) != want {
				t.Fatal(name, err)
			}
		}
	}
}

func TestPublishedServiceScripts(t *testing.T) {
	body, err := os.ReadFile("../../deploy/capybara.init")
	if err != nil {
		t.Fatal(err)
	}
	current := string(body)
	legacy := strings.Replace(current, "读取已保存的运行端口", "监听 8080", 1)
	// 按实际的 477 字节脚本复现旧版手动安装, 保留解释器行和空行.
	var compact strings.Builder
	for line := range strings.Lines(current) {
		if !strings.HasPrefix(strings.TrimSpace(line), "# ") {
			compact.WriteString(line)
		}
	}
	for _, script := range []string{legacy, current, compact.String()} {
		s, source := legacyService(t)
		if err := os.WriteFile(s.init, []byte(script), 0755); err != nil {
			t.Fatal(err)
		}
		for range 2 {
			if err := s.migrate(t.Context(), source, current); err != nil {
				t.Fatalf("%d byte script: %v", len(script), err)
			}
		}
		if b, err := os.ReadFile(filepath.Join(s.root, layout.Script)); err != nil || string(b) != script {
			t.Fatal("changed published init script", err)
		}
	}
	// 自定义命令与已知版本长度相同, 仍按完整内容区分.
	s, source := legacyService(t)
	custom := strings.Replace(compact.String(), "/usr/bin/capybara", "/usr/bin/replaced", 1)
	if len(custom) != 477 || custom == compact.String() {
		t.Fatal("unexpected compact script")
	}
	if err := os.WriteFile(s.init, []byte(custom), 0755); err != nil {
		t.Fatal(err)
	}
	if issue := MigrationProblem(s.migrate(t.Context(), source, current)); issue == nil || issue.Reason != "migration_script_content" {
		t.Fatal(issue)
	}
	if b, err := os.ReadFile(s.init); err != nil || string(b) != custom {
		t.Fatal("changed custom init script", err)
	}
}
