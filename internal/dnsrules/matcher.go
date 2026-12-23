package dnsrules

import "strings"

const ManualSource = "manual"

// 大型列表按匹配方式拆分. 每个域名仅保存一个很小的来源索引, IP 映射单独存放.
type hit struct {
	source  uint16
	allow   bool
	mapping uint32
}

// 自定义规则使用来源 0, 订阅按清单顺序编号. 放行例外仅优先于同一订阅的其他规则.
func (h hit) precedes(other hit) bool {
	if h.source != other.source {
		return h.source < other.source
	}
	return h.source != 0 && h.allow && !other.allow
}

type Matcher struct {
	rules     [3]map[string]hit
	sources   []Source
	addresses [][2]string
}

var modes = [3]string{"exact", "suffix", "subdomains"}

func (m *Matcher) add(r Rule, source uint16) {
	if !r.Enabled {
		return
	}
	i := 0
	if r.Match == "suffix" {
		i = 1
	} else if r.Match == "subdomains" {
		i = 2
	}
	if m.rules[i] == nil {
		m.rules[i] = map[string]hit{}
	}
	// 同名同范围仅保留优先规则. 排序改变后重新按清单构建索引.
	h := hit{source: source, allow: r.Action == "allow"}
	if old, ok := m.rules[i][r.Name]; ok && !h.precedes(old) {
		return
	}
	if r.Action == "map" {
		m.addresses = append(m.addresses, [2]string{r.IPv4, r.IPv6})
		h.mapping = uint32(len(m.addresses))
	}
	m.rules[i][r.Name] = h
}

// 每级域名最多查两次索引. 从最具体的范围开始, 仅更高优先级的来源或例外可替换结果.
func (m *Matcher) Match(name string) (Rule, Source) {
	name = strings.ToLower(strings.TrimSuffix(name, "."))
	var best hit
	var domain, match string
	for part := name; part != ""; {
		first := 0 // 完整域名先查精确匹配, 回溯父域先查仅子域名.
		if part != name {
			first = 2
		}
		for _, i := range [2]int{first, 1} {
			h, ok := m.rules[i][part]
			if ok && (domain == "" || h.precedes(best)) {
				best, domain, match = h, part, modes[i]
			}
		}
		if domain != "" && best.source == 0 {
			break
		}
		_, part, _ = strings.Cut(part, ".")
	}
	if domain == "" {
		return Rule{Action: "default"}, Source{}
	}
	r := Rule{Name: domain, Match: match, Enabled: true, Action: "block"}
	if best.allow {
		r.Action = "allow"
	} else if best.mapping != 0 {
		ip := m.addresses[best.mapping-1]
		r.Action, r.IPv4, r.IPv6 = "map", ip[0], ip[1]
	}
	return r, m.sources[best.source]
}

func (m *Matcher) Explain(name string) (Rule, string) {
	r, source := m.Match(name)
	return r, source.Name
}

func (m *Matcher) Lookup(name string) (Rule, bool) {
	r, _ := m.Explain(name)
	return r, r.Action == "block" || r.Action == "map"
}
