package meter

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"net/url"
	"strings"
	"unicode"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"
)

const nodeCacheLimit = 4 << 20

// selectedNodes 按原始订阅名索引单节点文件. 名称前缀及出站标记统一由 provider override 添加.
func selectedNodes(data []byte) map[string][]byte {
	if len(data) == 0 || len(data) > nodeCacheLimit || !utf8.Valid(data) {
		return nil
	}
	if trimmed := bytes.TrimSpace(data); !bytes.ContainsAny(trimmed, ": {}[]\t") {
		data = nodeBase64(trimmed)
		if len(data) == 0 || !utf8.Valid(data) {
			return nil
		}
	}
	for line := range bytes.SplitSeq(data, []byte("\n")) {
		line = bytes.TrimSpace(line)
		if len(line) == 0 || line[0] == '#' {
			continue
		}
		if scheme, _, ok := bytes.Cut(line, []byte("://")); ok && len(scheme) < 32 && !bytes.ContainsAny(scheme, " \t:") {
			return linkedNodes(data)
		}
		break
	}
	return structuredNodes(data)
}

// 与原订阅 provider 的 filter 和 exclude-type 一致. 名称中的空格有意义, 按原值匹配.
func validNodeName(s string) bool {
	return strings.TrimSpace(s) != "" && utf8.RuneCountInString(s) <= 256 &&
		strings.IndexFunc(s, unicode.IsControl) < 0 && !strings.ContainsRune(s, utf8.RuneError)
}

// 展开之前按别名的每次实际引用累计成本, 同时约束深度, 防止递归或共享大字符串放大输出.
func fitsNode(n *yaml.Node, budget *int, depth int) bool {
	*budget -= len(n.Value) + 16
	if *budget < 0 || depth > 64 || n.Kind == yaml.MappingNode && len(n.Content) > 1024 {
		return false
	}
	if n.Kind == yaml.AliasNode {
		return n.Alias != nil && fitsNode(n.Alias, budget, depth+1)
	}
	for _, child := range n.Content {
		if !fitsNode(child, budget, depth+1) {
			return false
		}
	}
	return true
}

func proxySequence(data []byte) *yaml.Node {
	// 在 YAML 语法树分配前拦截用极短条目填满大小上限的输入.
	size := bytes.Count(data, []byte(",")) + bytes.Count(data, []byte("\n"))
	size += bytes.Count(data, []byte("[")) + bytes.Count(data, []byte("{"))
	if size > 1<<17 {
		return nil
	}
	// 先定位 proxies, 仅解码其中的节点. 其它顶层字段可能来自完整路由配置.
	var doc yaml.Node
	if yaml.Unmarshal(data, &doc) != nil || len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
		return nil
	}
	var seq *yaml.Node
	fields := doc.Content[0].Content
	for i := 0; i < len(fields); i += 2 {
		if fields[i].Value != "proxies" {
			continue
		}
		if seq != nil {
			return nil
		}
		seq = fields[i+1]
		if seq.Kind == yaml.AliasNode {
			seq = seq.Alias
		}
	}
	return seq
}

func structuredNodes(data []byte) map[string][]byte {
	list := proxySequence(data)
	budget := nodeCacheLimit * 2
	if list == nil || list.Kind != yaml.SequenceNode || !fitsNode(list, &budget, 0) {
		return nil
	}
	nodes := make(map[string][]byte)
	remaining := nodeCacheLimit * 2
	for _, entry := range list.Content {
		var fields map[string]any
		if entry.Decode(&fields) != nil {
			continue
		}
		name, _ := fields["name"].(string)
		kind, _ := fields["type"].(string)
		switch strings.ToLower(kind) {
		case "", "direct", "reject", "reject-drop", "pass", "dns", "rematch":
			continue
		}
		if !validNodeName(name) || nodes[name] != nil {
			continue
		}
		// 紧凑 JSON 也可作为 YAML 读取, 每个文件只含一条已解析并展开锚点的代理配置.
		buf, err := json.Marshal(map[string]any{"proxies": []any{fields}})
		if err != nil || len(buf) > nodeCacheLimit {
			return nil
		}
		remaining -= len(buf)
		if remaining < 0 {
			return nil
		}
		nodes[name] = buf
	}
	if len(nodes) == 0 {
		return nil
	}
	return nodes
}

func nodeBase64(in []byte) []byte {
	enc := base64.StdEncoding
	if bytes.ContainsAny(in, "-_") {
		enc = base64.URLEncoding
	}
	if !bytes.HasSuffix(in, []byte("=")) {
		enc = enc.WithPadding(base64.NoPadding)
	}
	out := make([]byte, enc.DecodedLen(len(in)))
	n, err := enc.Decode(out, in)
	if err != nil {
		return nil
	}
	return out[:n]
}

// 链接仅提取名称. 保留原始行给官方内核解析节点协议、凭据和传输参数.
func linkedNodes(data []byte) map[string][]byte {
	nodes := make(map[string][]byte)
	for line := range bytes.SplitSeq(data, []byte("\n")) {
		line = bytes.TrimRight(line, " \r")
		name := linkName(string(line))
		if validNodeName(name) && nodes[name] == nil {
			nodes[name] = bytes.Clone(line)
		}
	}
	if len(nodes) == 0 {
		return nil
	}
	return nodes
}

func linkName(line string) string {
	scheme, body, ok := strings.Cut(line, "://")
	if !ok {
		return ""
	}
	scheme = strings.ToLower(scheme)
	switch scheme {
	case "vmess":
		if !strings.Contains(body, "#") {
			var info struct {
				Name string `json:"ps"`
			}
			if json.Unmarshal(nodeBase64([]byte(body)), &info) == nil {
				return info.Name
			}
			return ""
		}
	case "ssr":
		_, query, ok := strings.Cut(string(nodeBase64([]byte(body))), "/?")
		if !ok {
			return ""
		}
		params, err := url.ParseQuery(query)
		if err != nil {
			return ""
		}
		return string(nodeBase64([]byte(params.Get("remarks"))))
	case "hysteria2", "hy2", "hysteria2+realm", "hy2+realm":
		// 多端口链接的主机段可含逗号. 只解码片段, 加号仍然代表加号.
		_, frag, _ := strings.Cut(body, "#")
		name, _ := url.PathUnescape(frag)
		return name
	case "ss", "vless", "trojan", "hysteria", "tuic", "socks", "socks5", "socks5h", "http", "https", "anytls":
	default:
		return ""
	}
	u, err := url.Parse(line)
	if err != nil || u.Hostname() == "" {
		return ""
	}
	switch scheme {
	case "socks", "socks5", "socks5h", "http", "https", "anytls":
		if u.Port() == "" {
			return ""
		}
		if u.Fragment == "" {
			return u.Hostname() + ":" + u.Port()
		}
	}
	return u.Fragment
}
