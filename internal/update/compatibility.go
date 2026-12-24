package update

import (
	"errors"
	"slices"
	"strings"
)

const maxUpgradeSources = 30

var ErrIncompatible = errors.New("update: incompatible source version")

// 发布脚本将同一份名单写入发布说明首行和候选程序. 旧发布仍可用于判断已是最新版.
func upgradeSources(body string) string {
	const prefix = "<!-- capybara-upgrade-from:"
	line, rest, _ := strings.Cut(body, "\n")
	list, ok := strings.CutPrefix(strings.TrimSuffix(line, "\r"), prefix)
	if !ok || strings.Contains(rest, prefix) {
		return ""
	}
	list, ok = strings.CutSuffix(list, " -->")
	if !ok {
		return ""
	}
	// 后台任务只保留名单, 及时释放完整发布说明.
	return strings.Clone(list)
}

// CheckUpgrade 要求来源是目标版之前实际发布的正式版. 严格递减同时排除重复版本与越界版本.
func (r Release) CheckUpgrade(current string) error {
	source, valid := parseVersion(current)
	previous, targetValid := parseVersion(r.Version)
	if !valid || !targetValid || slices.Compare(previous[:], source[:]) <= 0 {
		return ErrIncompatible
	}
	matched := false
	count := 0
	for tag := range strings.SplitSeq(r.UpgradeFrom, ",") {
		next, valid := parseVersion(tag)
		count++
		if !valid || count > maxUpgradeSources || slices.Compare(previous[:], next[:]) <= 0 {
			return ErrInvalidRelease
		}
		matched = matched || source == next
		previous = next
	}
	if !matched {
		return ErrIncompatible
	}
	return nil
}
