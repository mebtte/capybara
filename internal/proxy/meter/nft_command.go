package meter

import (
	"fmt"
	"os/exec"
	"strconv"
	"strings"
)

const nftBin = "/usr/sbin/nft"

func (m *nftMeter) run(input, cmd string, args ...string) (string, error) {
	c := exec.CommandContext(m.ctx, cmd, args...)
	c.Stdin = strings.NewReader(input)
	out, err := c.Output()
	if err != nil {
		if m.ctx.Err() != nil {
			return "", m.ctx.Err()
		}
		if exit, ok := err.(*exec.ExitError); ok {
			return "", fmt.Errorf("%s: %w: %.300s", cmd, err, exit.Stderr)
		}
		return "", fmt.Errorf("代理流量命令执行失败: %v", err)
	}
	return string(out), nil
}

func (m *nftMeter) inspect() (string, error) {
	table, err := m.run("", nftBin, "-n", "list", "table", "inet", "capybara_proxy_meter")
	if err != nil {
		tables, check := m.run("", nftBin, "list", "tables", "inet")
		if check != nil || strings.Contains(tables, "table "+nftTable+"\n") {
			return "", err
		}
		return "", nil
	}
	if m.state.Epoch == "" || !strings.Contains(table, "chain cb_meter_"+m.state.Epoch+" {") ||
		!strings.Contains(table, "chain cb_output {") || !strings.Contains(table, "chain cb_input {") ||
		!strings.Contains(table, "map dispatch {") || strings.Count(table, "vmap @dispatch") != 3 {
		return "", errNFTConflict
	}
	return table, nil
}

func (m *nftMeter) apply(script string) error {
	// 同一批次再核对随机所有权链. 读表后若有其它程序抢先换表, 内核将拒绝整批写入.
	if !strings.HasPrefix(script, "create table ") {
		script = "flush chain " + nftTable + " cb_meter_" + m.state.Epoch + "\n" + script
	}
	_, err := m.run(script, nftBin, "-f", "-")
	return err
}

func (m *nftMeter) checkRoutes() error {
	for _, family := range []string{"-4", "-6"} {
		rules, err := m.run("", "/sbin/ip", family, "rule", "show")
		if err != nil {
			return err
		}
		if nftRouteConflict(rules) {
			return fmt.Errorf("%w, 请检查 ip %s rule 的 fwmark 掩码", errNFTConflict, family)
		}
	}
	return nil
}

func nftRouteConflict(rules string) bool {
	for line := range strings.SplitSeq(rules, "\n") {
		fields := strings.Fields(line)
		for i, v := range fields {
			if v != "fwmark" {
				continue
			}
			if i+1 >= len(fields) {
				return true
			}
			val, mask, hasMask := strings.Cut(fields[i+1], "/")
			want, err := strconv.ParseUint(val, 0, 32)
			if err != nil {
				return true
			}
			bits := uint32(0xffffffff)
			if hasMask {
				n, err := strconv.ParseUint(mask, 0, 32)
				if err != nil {
					return true
				}
				bits = uint32(n)
			}
			// SO_MARK 从零变成一个组合标记. 既检查新命中的规则, 也检查原先命中的零值规则.
			if bits&nftMask != 0 && (want == 0 || uint32(want)&^nftMask == 0 && uint32(want)&nftFlag == bits&nftFlag) {
				return true
			}
		}
	}
	return false
}
