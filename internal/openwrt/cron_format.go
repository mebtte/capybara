package openwrt

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"capybara/internal/store"
)

const (
	cronBegin = "# BEGIN capybara-reboot-v2"
	cronEnd   = "# END capybara-reboot-v2"
)

// 解析时间字段后逐字核对带有重启保护的命令. 停用时用注释保留时间和星期.
var cronEntry = regexp.MustCompile(`^(# )?([0-9]{1,2})[ \t]+([0-9]{1,2})[ \t]+\*[ \t]+\*[ \t]+(\*|[0-6](,[0-6]){0,6})[ \t]+`)

func parseCronEntry(line, command string) (store.RebootPlan, error) {
	m := cronEntry.FindStringSubmatch(line)
	if m == nil || line[len(m[0]):] != command {
		return store.RebootPlan{}, ErrCronConflict
	}
	minute, _ := strconv.Atoi(m[2])
	hour, _ := strconv.Atoi(m[3])
	p := store.DefaultRebootPlan()
	p.Time, p.Enabled = fmt.Sprintf("%02d:%02d", hour, minute), m[1] == ""
	if m[4] != "*" {
		p.Days = nil
		for _, raw := range strings.Split(m[4], ",") {
			day, _ := strconv.Atoi(raw)
			if day == 0 {
				day = 7
			}
			p.Days = append(p.Days, day)
		}
		slices.Sort(p.Days)
	}
	if !p.Valid() {
		return store.RebootPlan{}, ErrCronConflict
	}
	return p, nil
}

// 使用路由器本地时间. BusyBox crond 的星期编号为 0 到 6, 周日对应 0.
func rebootExpression(p store.RebootPlan) string {
	minute, _ := strconv.Atoi(p.Time[3:])
	hour, _ := strconv.Atoi(p.Time[:2])
	days := "*"
	if len(p.Days) != 7 {
		var values []string
		for _, day := range slices.Sorted(slices.Values(p.Days)) {
			values = append(values, strconv.Itoa(day%7))
		}
		days = strings.Join(values, ",")
	}
	return fmt.Sprintf("%d %d * * %s", minute, hour, days)
}

func cronBlock(p store.RebootPlan) string {
	prefix := ""
	if !p.Enabled {
		prefix = "# "
	}
	return fmt.Sprintf("%s\n%s%s %s\n%s\n", cronBegin, prefix, rebootExpression(p), scheduledCommand, cronEnd)
}

type cronSection struct {
	plan       store.RebootPlan
	start, end int
}

func (s cronSection) present() bool { return s.end > 0 }

func parseCron(body string) (cronSection, error) {
	return parseCronCommand(body, scheduledCommand)
}

// 记录原文件的字节范围, 只替换完整且唯一的受管段. 升级旧命令也核对整个计划.
func parseCronCommand(body, command string) (cronSection, error) {
	s := cronSection{plan: store.DefaultRebootPlan()}
	offset, step := 0, 0
	for raw := range strings.SplitAfterSeq(body, "\n") {
		line := strings.Trim(raw, " \t\r\n")
		switch {
		case step == 1:
			var err error
			s.plan, err = parseCronEntry(line, command)
			if err != nil {
				return cronSection{}, err
			}
			step = 2
		case step == 2:
			if line != cronEnd {
				return cronSection{}, ErrCronConflict
			}
			s.end, step = offset+len(raw), 0
		case line == cronBegin && !s.present():
			s.start, step = offset, 1
		case strings.HasPrefix(line, "# BEGIN capybara-reboot") || strings.HasPrefix(line, "# END capybara-reboot"):
			return cronSection{}, ErrCronConflict
		}
		offset += len(raw)
	}
	if step != 0 {
		return cronSection{}, ErrCronConflict
	}
	return s, nil
}

func (s cronSection) replace(body string, p store.RebootPlan) string {
	if s.present() {
		return body[:s.start] + cronBlock(p) + body[s.end:]
	}
	if body != "" && !strings.HasSuffix(body, "\n") {
		body += "\n"
	}
	return body + cronBlock(p)
}
