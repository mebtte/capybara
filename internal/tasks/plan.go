package tasks

import (
	"errors"
	"fmt"
	"math/bits"
	"strconv"
	"strings"
)

// 每个字段至多 60 个取值. 写入前先解析全部字段, 预览使用同一组匹配位.
type schedule struct {
	expression                             string
	minutes, hours, days, months, weekdays uint64
}

func compilePlans(plans []Plan) ([]schedule, error) {
	if len(plans) > 32 {
		return nil, errors.New("每个任务最多添加 32 条运行计划")
	}
	var active []schedule
	for i, p := range plans {
		// 停用中的计划也随任务持久化, 再次启用时沿用原表达式.
		rule, err := parsePlan(p)
		if err != nil {
			return nil, fmt.Errorf("计划 %d · %w", i+1, err)
		}
		if p.Enabled {
			active = append(active, rule)
		}
	}
	return active, nil
}

func Expressions(plans []Plan) ([]string, error) {
	rules, err := compilePlans(plans)
	if err != nil {
		return nil, err
	}
	out := make([]string, len(rules))
	for i, rule := range rules {
		out[i] = rule.expression
	}
	return out, nil
}

func parsePlan(p Plan) (schedule, error) {
	if len(p.Cron) > 256 {
		return schedule{}, errors.New("Cron 表达式最多 256 字节")
	}
	// 校验原始字节, 防止换行或附加命令进入 root 任务表.
	for _, c := range p.Cron {
		if (c < '0' || c > '9') && !strings.ContainsRune(" \t*,-/", c) {
			return schedule{}, errors.New("Cron 支持数字, *, 逗号, - 和 /")
		}
	}
	fields := strings.Fields(p.Cron)
	if len(fields) != 5 {
		return schedule{}, errors.New("请按 分 时 日 月 星期 填写 5 个字段")
	}
	if !matchesKind(p.Kind, fields) {
		return schedule{}, errors.New("请核对计划类型和 Cron 表达式")
	}

	s := schedule{expression: strings.Join(fields, " ")}
	for i, f := range []struct {
		mask     *uint64
		label    string
		min, max int
	}{
		{&s.minutes, "分钟", 0, 59},
		{&s.hours, "小时", 0, 23},
		{&s.days, "日期", 1, 31},
		{&s.months, "月份", 1, 12},
		{&s.weekdays, "星期", 0, 6},
	} {
		*f.mask = parseField(fields[i], f.min, f.max)
		if *f.mask == 0 {
			return schedule{}, fmt.Errorf("请检查%s字段 (%d-%d)", f.label, f.min, f.max)
		}
	}

	// BusyBox crond 仅在日期和星期都有限制时取并集. 它通过位图是否覆盖
	// 全部取值判断限制, 包括日期的第 0 位以及星期 0-6 的完整列表.
	if s.days == 1<<32-1 {
		s.days = 0
	} else if s.weekdays == 1<<7-1 {
		s.weekdays = 0
	}
	if s.weekdays == 0 {
		// 日期 1 起算, 第一次可选日期必须存在于至少一个选中的月份.
		first := bits.TrailingZeros64(s.days &^ 1)
		for month, days := range [...]int{31, 29, 31, 30, 31, 30, 31, 31, 30, 31, 30, 31} {
			if s.months&(1<<(month+1)) != 0 && first <= days {
				return s, nil
			}
		}
		return schedule{}, errors.New("请检查月份和日期组合")
	}
	return s, nil
}

// 简易编辑器只能显示固定的几种表达式, 额外限制通过自定义 Cron 编辑.
func matchesKind(kind string, f []string) bool {
	number := func(s string) bool { return !strings.ContainsAny(s, "*/,-") }
	m, h, d, month, w := f[0], f[1], f[2], f[3], f[4]
	if kind == "cron" {
		return true
	}
	if month != "*" || kind != "week" && w != "*" || kind != "month" && d != "*" {
		return false
	}
	switch kind {
	case "step":
		if h != "*" || !strings.HasPrefix(m, "*/") {
			return false
		}
		// 简易编辑器的间隔需正好整除一小时, 保持跨小时的运行频率一致.
		n, err := strconv.Atoi(m[2:])
		return err == nil && n > 0 && n < 60 && 60%n == 0
	case "hour":
		return h == "*" && number(m)
	case "daily", "month":
		return number(m) && number(h) && (kind == "daily" || number(d))
	case "week":
		var seen [7]bool
		for day := range strings.SplitSeq(w, ",") {
			if len(day) != 1 || day[0] < '0' || day[0] > '6' || seen[day[0]-'0'] {
				return false
			}
			seen[day[0]-'0'] = true
		}
		return number(m) && number(h)
	}
	return false
}

func parseField(field string, low, high int) uint64 {
	var mask uint64
	for part := range strings.SplitSeq(field, ",") {
		span, interval, stepped := strings.Cut(part, "/")
		step := 1
		if stepped {
			n, err := strconv.ParseUint(interval, 10, 31)
			if err != nil || n == 0 {
				return 0
			}
			step = min(int(n), 60)
		}
		start, end := low, high
		if span == "*" {
			// BusyBox 日期通配符从下标 0 开始. 例如 */2 对应偶数日.
			if high == 31 {
				start = 0
			}
		} else {
			a, b, ranged := strings.Cut(span, "-")
			if !ranged {
				if stepped {
					return 0
				}
				b = a
			}
			first, aErr := strconv.ParseUint(a, 10, 8)
			last, bErr := strconv.ParseUint(b, 10, 8)
			start, end = int(first), int(last)
			if aErr != nil || bErr != nil || start < low || end < start || end > high {
				return 0
			}
		}
		for i := start; i <= end; i += step {
			mask |= 1 << i
		}
	}
	return mask
}
