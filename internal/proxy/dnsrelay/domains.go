package dnsrelay

import (
	"bufio"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"
)

// 用随代理安装的内核解码 MRS, 与流量分流共用同一份域名库. 完整读完且进程成功退出后才交付结果.
func loadDomains(ctx context.Context, mihomo, mrs string) (func(string) bool, error) {
	target := "/dev/stdout"
	// 精简固件可能只挂载了 procfs, 直接使用子进程的标准输出描述符.
	if _, err := os.Lstat(target); os.IsNotExist(err) {
		target = "/proc/self/fd/1"
	}
	cmd := exec.CommandContext(ctx, mihomo, "convert-ruleset", "domain", "mrs", mrs, target)
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	index, readErr := readDomains(out)
	if readErr != nil {
		// 输出超限或损坏时停止写端, 避免等待仍在写满管道的子进程.
		_ = cmd.Process.Kill()
	}
	waitErr := cmd.Wait()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if readErr != nil {
		return nil, readErr
	}
	if waitErr != nil {
		return nil, waitErr
	}
	return index.matches, nil
}

// 十余万个域名共用一块字符串. 每条记录前存一个长度字节, 排序和二分查找只需 32 位偏移.
type domainIndex struct {
	data    strings.Builder
	offsets []uint32
}

func (d *domainIndex) at(offset uint32) string {
	s := d.data.String()[offset:]
	return s[1 : 1+int(s[0])]
}

func readDomains(src io.Reader) (*domainIndex, error) {
	const maxBytes = 8 << 20
	const maxRules = 500000
	d := &domainIndex{}
	scan := bufio.NewScanner(src)
	scan.Buffer(make([]byte, 1024), 1024)
	for scan.Scan() {
		rule := strings.ToLower(scan.Text())
		if len(d.offsets) >= maxRules || d.data.Len()+len(rule)+1 > maxBytes || !validDomainRule(rule) {
			return nil, errors.New("代理域名规则格式错误或超出容量")
		}
		d.offsets = append(d.offsets, uint32(d.data.Len()))
		d.data.WriteByte(byte(len(rule)))
		d.data.WriteString(rule)
	}
	if err := scan.Err(); err != nil {
		return nil, err
	}
	if len(d.offsets) == 0 {
		return nil, errors.New("代理域名规则为空")
	}
	slices.SortFunc(d.offsets, func(a, b uint32) int { return strings.Compare(d.at(a), d.at(b)) })
	return d, nil
}

func validDomainRule(rule string) bool {
	switch {
	case strings.HasPrefix(rule, "+."), strings.HasPrefix(rule, "*."):
		rule = rule[2:]
	case strings.HasPrefix(rule, "."):
		rule = rule[1:]
	}
	if len(rule) == 0 || len(rule) > 253 {
		return false
	}
	for label := range strings.SplitSeq(rule, ".") {
		if len(label) == 0 || len(label) > 63 {
			return false
		}
		for _, c := range label {
			if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
				return false
			}
		}
	}
	return true
}

func (d *domainIndex) has(rule string) bool {
	_, ok := slices.BinarySearchFunc(d.offsets, rule, func(offset uint32, key string) int {
		return strings.Compare(d.at(offset), key)
	})
	return ok
}

// Mihomo 的 +. 包含根域, . 仅包含子域, *. 只匹配一层子域. 每次按完整标签截取后缀.
func (d *domainIndex) matches(name string) bool {
	name = strings.ToLower(strings.TrimSuffix(name, "."))
	if d.has(name) {
		return true
	}
	for first := true; ; first = false {
		if d.has("+." + name) {
			return true
		}
		i := strings.IndexByte(name, '.')
		if i < 0 {
			return false
		}
		if d.has(name[i:]) || first && d.has("*"+name[i:]) {
			return true
		}
		name = name[i+1:]
	}
}
