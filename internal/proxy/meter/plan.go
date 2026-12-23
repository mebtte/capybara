package meter

import (
	"errors"
	"maps"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

type object = map[string]any

type plan struct {
	Secret   string
	Template string
	Caches   map[string]string
	Routes   []route
}
type route struct {
	Source, Target, Group string
	Subscriptions         []string
}

type planner struct {
	plan
	config    object
	providers object
	targets   map[string][]string
	names     map[string]string
	bindings  []Binding
	groups    map[Key]string
}

const pickedPrefix = "picked-"

var cachePath = regexp.MustCompile(`^\./providers/(s[0-9a-f]{16})-[0-9a-f]{16}\.yaml$`)
var groupName = regexp.MustCompile(`^([sg][0-9a-f]{16}|dns-g[0-9a-f]{16}|rule-update|program-update)$`)
var badPlan = errors.New("代理流量出口配置异常")

func newPlanner(main object, names map[string]string) (*planner, error) {
	p := &planner{config: main, targets: map[string][]string{}, names: names, groups: map[Key]string{}}
	p.Secret, _ = main["secret"].(string)
	p.Caches = make(map[string]string)
	p.providers, _ = main["proxy-providers"].(object)
	if p.Secret == "" || len(p.providers) != len(names) {
		return nil, badPlan
	}
	for _, id := range slices.Sorted(maps.Keys(names)) {
		provider, ok := p.providers["src-"+id].(object)
		if !ok {
			return nil, badPlan
		}
		path, _ := provider["path"].(string)
		if _, ok := provider["override"].(object); !ok {
			return nil, badPlan
		}
		if m := cachePath.FindStringSubmatch(path); len(m) != 2 || m[1] != id {
			return nil, badPlan
		}
		p.Caches[id] = path
		p.bindings = append(p.bindings, Binding{Key: Key{"test", id}, Name: names[id]})
	}
	groups, _ := main["proxy-groups"].([]any)
	for _, raw := range groups {
		g, _ := raw.(object)
		name, _ := g["name"].(string)
		if !groupName.MatchString(name) {
			return nil, badPlan
		}
		use, _ := g["use"].([]any)
		for _, src := range use {
			provider, _ := src.(string)
			id := strings.TrimPrefix(provider, "src-")
			if _, ok := names[id]; !ok {
				return nil, badPlan
			}
			p.targets[name] = append(p.targets[name], id)
		}
	}
	return p, nil
}

// 每个来源沿用原分组的成员与顺序. 多个 IP 和两份规则更新共享对应的出口.
func (p *planner) outlet(source, target string) string {
	ids := p.targets[target]
	if len(ids) == 0 {
		return target
	}
	key := Key{source, target}
	if g, ok := p.groups[key]; ok {
		return g
	}
	group := "meter-" + strings.ReplaceAll(source, ":", "") + "-" + target
	p.groups[key] = group
	p.Routes = append(p.Routes, route{source, target, group, ids})
	for _, id := range ids {
		p.bindings = append(p.bindings, Binding{Key: Key{source, id}, Name: p.names[id]})
	}
	return group
}

func (p *planner) rewrite(list []any, source string) error {
	for i, v := range list {
		rule, _ := v.(string)
		pos := strings.LastIndexByte(rule, ',') + 1
		if pos == 0 {
			return badPlan
		}
		list[i] = rule[:pos] + p.outlet(source, rule[pos:])
	}
	return nil
}

// 只替换代理分支的末尾目标. 智能分流中的直连规则和失去来源映射时的拒绝策略沿用模板.
func (p *planner) dispatch(owners map[string]string) error {
	subs, _ := p.config["sub-rules"].(object)
	rules, _ := p.config["rules"].([]any)
	if len(rules) == 0 {
		return badPlan
	}
	for j, raw := range rules {
		s, ok := raw.(string)
		if !ok {
			return badPlan
		}
		cidr, ok := strings.CutPrefix(s, "SUB-RULE,(SRC-IP-CIDR,")
		if !ok {
			continue
		}
		addr, _, _ := strings.Cut(cidr, "/")
		mac := owners[addr]
		i := strings.LastIndexByte(s, ',') + 1
		base := s[i:]
		original, ok := subs[base].([]any)
		if !ok || mac == "" {
			return badPlan
		}
		key := base + "-" + strings.ReplaceAll(mac, ":", "")
		rules[j] = s[:i] + key
		if subs[key] != nil {
			continue
		}
		own := slices.Clone(original)
		if err := p.rewrite(own, mac); err != nil {
			return err
		}
		subs[key] = own
	}
	for _, entry := range [][2]string{{"dns-upstream", "dns"}, {"system-doh", "dns"}, {"program-update", "update"}} {
		list, _ := subs[entry[0]].([]any)
		if err := p.rewrite(list, entry[1]); err != nil {
			return err
		}
	}
	providers, _ := p.config["rule-providers"].(object)
	for _, provider := range providers {
		rule, _ := provider.(object)
		if target, ok := rule["proxy"].(string); ok {
			rule["proxy"] = p.outlet("rules", target)
		}
	}
	return nil
}

func (r route) provider(id string) string { return r.Group + "-" + id }
func (r route) file(dir, template, id string) string {
	return filepath.Join(dir, "picked", template+"-"+r.Target+"-"+id+".yaml")
}

// 同一目标的所有设备共享一份选中节点文件. 标记在各自 provider 的 override 中注入,
// 独立的原始 provider 统一测速, 文件副本仅承载当前节点, 原分组保持随时可用.
func (p *planner) apply(dir string, marks map[Key]uint32) {
	for id := range p.Caches {
		src := p.providers["src-"+id].(object)
		src["override"].(object)["routing-mark"] = marks[Key{"test", id}]
	}
	groups, _ := p.config["proxy-groups"].([]any)
	for _, r := range p.Routes {
		var use []string
		for _, id := range r.Subscriptions {
			src := p.providers["src-"+id].(object)
			override := maps.Clone(src["override"].(object))
			override["routing-mark"] = marks[Key{r.Source, id}]
			override["additional-prefix"] = pickedPrefix + id + ":"
			name := r.provider(id)
			p.providers[name] = object{"type": "file", "path": r.file(dir, p.Template, id), "override": override}
			// 原订阅参与 Touch, 只在有实际流量时继续测速. 下面的过滤式仅选择文件节点.
			use = append(use, name, "src-"+id)
		}
		// Mihomo 按多段 filter 的顺序排列选项. 占位的拒绝节点被排除, 首次同步前走原分组.
		groups = append(groups, object{"type": "select", "name": r.Group, "proxies": []string{r.Target}, "use": use,
			"filter": "^" + pickedPrefix + "s[0-9a-f]{16}:\x60^" + regexp.QuoteMeta(r.Target) + "$", "exclude-type": "reject", "hidden": true})
	}
	p.config["proxy-groups"] = groups
}
