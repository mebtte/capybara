package openwrt

import (
	"errors"
	"syscall"

	"capybara/internal/layout"
)

// MigrationIssue 只向恢复面板提供固定的检查项和安装路径.
type MigrationIssue struct {
	Reason string `json:"reason,omitempty"`
	Path   string `json:"path,omitempty"`
}

type installError struct {
	error
	issue MigrationIssue
}

func (e *installError) Unwrap() error { return e.error }

// 在检查点登记预定路径. 保留底层错误供命令行及临时故障分类使用.
func installCheck(reason, path string, err error) error {
	if err == nil {
		return nil
	}
	return &installError{err, MigrationIssue{Reason: reason, Path: path}}
}

// MigrationProblem 在同一次迁移结果中提取原因, 查询进度时沿用上次检查的结论.
func MigrationProblem(err error) *MigrationIssue {
	if !errors.Is(err, ErrMigrationConflict) {
		return nil
	}
	var issue MigrationIssue
	var check *installError
	if errors.As(err, &check) {
		issue = check.issue
	}
	switch {
	case errors.Is(err, errRegistrationConflict):
		issue.Reason = "migration_procd"
	case errors.Is(err, syscall.EXDEV):
		issue.Reason = "migration_filesystem"
	case errors.Is(err, layout.ErrExchangeUnsupported):
		issue.Reason = "migration_exchange"
	case errors.Is(err, layout.ErrDataConflict):
		issue = MigrationIssue{Reason: "migration_occupied", Path: layout.Data}
	case errors.Is(err, errScriptContent):
		issue.Reason = "migration_script_content"
	}
	return &issue
}
