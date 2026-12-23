package openwrt

import (
	"path/filepath"
	"regexp"
	"strings"
)

type trafficCommand struct {
	schedule, name, marker string
}

var (
	archiveCommand   = trafficCommand{"15 3", "archive-traffic", "# capybara-traffic"}
	dnsSampleCommand = trafficCommand{"* *", "sample-dns", "# capybara-dns-sample"}
	sampleCommand    = trafficCommand{"0 *", "sample-traffic", "# capybara-sample"}
)

// cron 以 root 运行. 路径允许普通文件名和空格, 并作为单个带引号的参数传给独立命令.
var trafficPath = regexp.MustCompile(`^/[\pL\pN ._/-]+$`)

func validTrafficPath(path string) bool {
	return len(path) <= 512 && trafficPath.MatchString(path) && filepath.Clean(path) == path
}

func (c trafficCommand) line(path string) string {
	guard := ""
	// DNS 服务停用且末次汇总已归档时, shell 直接结束, 只在有数据时启动采样进程.
	if c == dnsSampleCommand {
		guard = "{ [ -S /var/run/capybara-dns/lookup.sock ] || [ -f /var/run/capybara-doh/health.json ] || [ -f /var/run/capybara-dns-stats/pending ]; } && "
	}
	return c.schedule + " * * * " + guard + "/usr/bin/capybara -db '" + path + "' " + c.name +
		` 2>&1 | /usr/bin/logger -p user.info -t "capybara[$$]" ` + c.marker + "-v1"
}

// 每条命令独立识别注释, 重复和被改写的任务. 排除数据库路径中的同名片段.
func (c trafficCommand) lines(body string) []string {
	var found []string
	for line := range strings.SplitSeq(body, "\n") {
		_, args, ok := strings.Cut(line, "/usr/bin/capybara")
		if db, quoted := strings.CutPrefix(args, " -db '"); quoted {
			if _, tail, end := strings.Cut(db, "'"); end {
				args = tail
			}
		}
		if strings.Contains(line, c.marker) || ok && strings.Contains(args, c.name) {
			found = append(found, line)
		}
	}
	return found
}

func (c trafficCommand) present(body string) bool {
	lines := c.lines(body)
	if len(lines) != 1 {
		return false
	}
	_, rest, _ := strings.Cut(lines[0], "'")
	path, _, _ := strings.Cut(rest, "'")
	return validTrafficPath(path) && lines[0] == c.line(path)
}

// WAN 每小时采样, DNS 每分钟采样. 只有受管 nlbwmon 目录额外部署每日清理.
// 自管或已卸载时只撤销当前库的原版清理命令, 保留管理员修改.
func (t archiveTarget) plan(body string) (string, []string, error) {
	var current []string
	for _, cmd := range []trafficCommand{archiveCommand, sampleCommand, dnsSampleCommand} {
		if cmd == archiveCommand && t.PreserveArchive {
			continue
		}
		line := cmd.line(t.Path)
		found := cmd.lines(body)
		if cmd == archiveCommand && t.Dir == "" {
			if len(found) == 1 && found[0] == line {
				current = append(current, line)
				before, after, _ := strings.Cut(body, line)
				body = before + strings.TrimPrefix(after, "\n")
			}
			continue
		}
		current = append(current, found...)
		if len(found) > 1 || len(found) == 1 && found[0] != line {
			return "", current, ErrCronConflict
		}
		if len(found) == 0 {
			if body != "" && !strings.HasSuffix(body, "\n") {
				body += "\n"
			}
			body += line + "\n"
		}
	}
	return body, current, nil
}
