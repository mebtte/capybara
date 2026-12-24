package openwrt

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"capybara/internal/layout"
	"capybara/internal/tasks"
)

// SyncPlan 使用路由器时间. 每小时计划仅使用分钟, 每周计划以 0 表示星期日.
type SyncPlan struct {
	Kind string `json:"kind"`
	Time string `json:"time"`
	Day  int    `json:"day"`
}

func (p SyncPlan) Valid() bool {
	if len(p.Time) != 5 {
		return false
	}
	if _, err := time.Parse("15:04", p.Time); err != nil {
		return false
	}
	switch p.Kind {
	case "hour":
		return p.Day == 0 && p.Time[:2] == "00"
	case "daily":
		return p.Day == 0
	case "week":
		return p.Day >= 0 && p.Day <= 6
	default:
		return false
	}
}

// 同步和备份错开运行. 独立的 DNS 订阅内容更新始终在整点检查.
func (cmd syncCommand) defaultPlan() SyncPlan {
	switch cmd {
	case hostsCommand:
		return SyncPlan{Kind: "daily", Time: "00:03"}
	case feedsCommand:
		return SyncPlan{Kind: "daily", Time: "00:05"}
	case backupTasksCommand:
		return SyncPlan{Kind: "daily", Time: "00:07"}
	case outletsCommand:
		return SyncPlan{Kind: "daily", Time: "00:09"}
	case updateDNSCommand:
		return SyncPlan{Kind: "hour", Time: "00:00"}
	default:
		return SyncPlan{Kind: "daily", Time: "00:00"}
	}
}

func (p SyncPlan) expression() string {
	t, _ := time.Parse("15:04", p.Time)
	hour, day := strconv.Itoa(t.Hour()), "*"
	if p.Kind == "hour" {
		hour = "*"
	} else if p.Kind == "week" {
		day = strconv.Itoa(p.Day)
	}
	return fmt.Sprintf("%d %s * * %s", t.Minute(), hour, day)
}

func (p SyncPlan) next(now time.Time) int64 {
	next, err := tasks.Preview([]tasks.Plan{{Kind: p.Kind, Enabled: true, Cron: p.expression()}}, now)
	if err != nil || len(next) == 0 {
		return 0
	}
	return next[0]
}

func (cmd syncCommand) lineAt(expression string) string {
	return expression + " " + layout.Bin + " " + string(cmd) + " # capybara-" + string(cmd) + "-v1"
}

func (cmd syncCommand) line() string {
	return cmd.planLine(cmd.defaultPlan(), true)
}

// 旧版已有的默认计划保留原格式. 自选周期在注释中保存参数, 停用时只留下参数.
func (cmd syncCommand) planLine(p SyncPlan, enabled bool) string {
	if p == cmd.defaultPlan() {
		if !enabled {
			return ""
		}
		switch cmd {
		case rulesCommand, hostsCommand, backupTasksCommand, updateDNSCommand:
			return cmd.lineAt(p.expression())
		}
	}
	marker := fmt.Sprintf("# capybara-%s-v2 %s %s %d", cmd, p.Kind, p.Time, p.Day)
	if !enabled {
		return marker
	}
	return p.expression() + " " + layout.Bin + " " + string(cmd) + " " + marker
}

type syncEntry struct {
	line    string
	plan    SyncPlan
	enabled bool
}

// 从受管标记还原参数并重新生成整行, 确认表达式和命令均与保存时一致.
func (cmd syncCommand) parseLine(line string) (SyncPlan, bool) {
	if line == cmd.line() {
		return cmd.defaultPlan(), true
	}
	if cmd == updateDNSCommand {
		return SyncPlan{}, false
	}
	if line == cmd.previousLine() || cmd == feedsCommand && line == cmd.lineAt("0 * * * *") {
		p := SyncPlan{Kind: "hour", Time: "00:00"}
		if cmd == backupTasksCommand {
			p.Time = "00:07"
		}
		return p, true
	}
	_, args, found := strings.Cut(line, "# capybara-"+string(cmd)+"-v2 ")
	parts := strings.SplitN(args, " ", 4)
	if !found || len(parts) != 3 {
		return SyncPlan{}, false
	}
	day, err := strconv.Atoi(parts[2])
	p := SyncPlan{Kind: parts[0], Time: parts[1], Day: day}
	return p, err == nil && p.Valid() && line == cmd.planLine(p, !strings.HasPrefix(line, "#"))
}

func (cmd syncCommand) match(body string) (syncEntry, error) {
	entry := syncEntry{plan: cmd.defaultPlan()}
	for line := range strings.SplitSeq(body, "\n") {
		if strings.Contains(line, "# capybara-"+string(cmd)) || strings.Contains(line, layout.Bin+" "+string(cmd)) {
			plan, ok := cmd.parseLine(line)
			if !ok || entry.line != "" {
				return syncEntry{}, ErrCronConflict
			}
			entry = syncEntry{line: line, plan: plan, enabled: !strings.HasPrefix(line, "#")}
		}
	}
	return entry, nil
}
