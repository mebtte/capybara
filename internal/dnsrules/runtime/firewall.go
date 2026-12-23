package runtime

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"strings"
)

const (
	table = "inet capybara_dns"
	owner = "cb_dns_v1"
	renew = "flush set " + table + " clients\n"
)

var ifname = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9_.-]{0,14}$`)

// 在 fw4 核对原始 53 端口后改写本机收包端口, 回包在连接跟踪前还原.
// 代理在 prerouting 已将其流量转往 19053, dnsmasq 的本机查询继续走回环.
func rules(ports []string) (string, error) {
	var lan []string
	for _, p := range ports {
		if !ifname.MatchString(p) || p == "lo" {
			return "", errors.New("DNS 网络接口异常")
		}
		lan = append(lan, `"`+p+`"`)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "create table %s\nadd chain %s %s\n", table, table, owner)
	fmt.Fprintf(&b, "add chain %s ingress { type filter hook input priority 100; policy accept; }\n", table)
	fmt.Fprintf(&b, "add rule %s ingress iifname != \"lo\" meta l4proto { tcp, udp } th dport 19058 drop\n", table)
	// 监控进程每 10 秒续期. 持续崩溃或网络状态不可读时, 内核自动恢复原 53 端口.
	fmt.Fprintf(&b, "add set %s clients { type ifname; flags timeout; timeout 25s; }\n", table)
	fmt.Fprintf(&b, "add chain %s replies { type filter hook output priority -305; policy accept; }\n", table)
	for _, proto := range []string{"tcp", "udp"} {
		fmt.Fprintf(&b, "add rule %s ingress iifname @clients %s dport 53 %s dport set 19058\n", table, proto, proto)
		fmt.Fprintf(&b, "add rule %s replies oifname @clients %s sport 19058 %s sport set 53\n", table, proto, proto)
	}
	b.WriteString(renew)
	if len(lan) > 0 {
		fmt.Fprintf(&b, "add element %s clients { %s }\n", table, strings.Join(lan, ", "))
	}
	return b.String(), nil
}

func nft(ctx context.Context, input string, args ...string) (string, error) {
	command := exec.CommandContext(ctx, "/usr/sbin/nft", args...)
	command.Stdin = strings.NewReader(input)
	out, err := command.Output()
	if err != nil {
		if e, ok := err.(*exec.ExitError); ok {
			return "", fmt.Errorf("DNS 防火墙配置异常, %.240s", e.Stderr)
		}
		return "", err
	}
	return string(out), nil
}

// 任意写入前核对专用表及所有权链. 同批次内再次核对, 防止误删同名表.
func firewall(ctx context.Context, next, previous string) error {
	old, err := nft(ctx, "", "-n", "list", "table", "inet", "capybara_dns")
	if err != nil {
		tables, check := nft(ctx, "", "list", "tables", "inet")
		if check != nil || strings.Contains(tables, "table "+table+"\n") {
			return err
		}
		if next == "" {
			return nil
		}
	} else {
		if !strings.Contains(old, "chain "+owner+" {") {
			return errors.New("DNS 防火墙表与现有配置冲突")
		}
		if previous == next && next != "" && strings.Contains(old, "set clients {") && strings.Count(old, "@clients") == 4 {
			_, elements, _ := strings.Cut(next, renew)
			_, err = nft(ctx, "flush chain "+table+" "+owner+"\n"+renew+elements, "-f", "-")
			return err
		}
		next = "flush chain " + table + " " + owner + "\ndelete table " + table + "\n" + next
	}
	_, err = nft(ctx, next, "-f", "-")
	return err
}
