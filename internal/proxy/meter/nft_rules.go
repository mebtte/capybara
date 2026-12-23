package meter

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// 使用 OpenWrt 精简版 nft 的文本输出. 规则只含整数, 订阅名和设备标识始终保存在私有目录.
var nftCounters = regexp.MustCompile(`counter packets [0-9]+ bytes ([0-9]+) comment "(up|down)_([0-9a-f]{8})"`)
var nftTargets = regexp.MustCompile(`(0x[0-9a-f]+|[0-9]+) : goto m([0-9a-f]{8})`)

type nftValues struct {
	up, down uint64
	seen     uint8
}

// 只接受完整成对的方向计数. 单次 nft 批量提交前后的两种状态都可安全重试.
func (s *nftState) parse(table string) (map[uint32]nftValues, error) {
	values := make(map[uint32]nftValues, len(s.Entries))
	for _, v := range nftCounters.FindAllStringSubmatch(table, -1) {
		n, err := strconv.ParseUint(v[1], 10, 64)
		id, _ := strconv.ParseUint(v[3], 16, 32)
		mark := uint32(id)
		row := values[mark]
		flag, dst := uint8(1), &row.up
		if v[2] == "down" {
			flag, dst = 2, &row.down
		}
		if err != nil || row.seen&flag != 0 {
			return nil, errNFTConflict
		}
		*dst = n
		row.seen |= flag
		values[mark] = row
	}
	matched := 0
	for i, e := range s.Entries {
		if row, ok := values[e.Mark]; ok {
			if row.seen != 3 {
				return nil, errNFTConflict
			}
			matched++
		} else if i < s.Installed {
			return nil, errNFTConflict
		}
	}
	if matched != len(values) {
		return nil, errNFTConflict
	}
	return values, nil
}

func (s *nftState) readCounts(table string) error {
	if table == "" {
		return errNFTConflict
	}
	values, err := s.parse(table)
	if err != nil {
		return err
	}
	for i, e := range s.Entries {
		if v, ok := values[e.Mark]; ok {
			s.Entries[i].Upload = v.up
			s.Entries[i].Download = v.down
		}
	}
	return nil
}

func (s *nftState) batch(table string) (string, error) {
	var out strings.Builder
	if table == "" {
		fmt.Fprintf(&out, "create table %s\nadd chain %s cb_meter_%s\n", nftTable, nftTable, s.Epoch)
		fmt.Fprintf(&out, "add map %s dispatch { type mark : verdict; }\n", nftTable)
		for _, hook := range []string{"output", "input"} {
			fmt.Fprintf(&out, "add chain %s cb_%s { type filter hook %s priority -145; policy accept; }\n", nftTable, hook, hook)
		}
		// goto 使每包只走一条计数链. 缺少 socket 标记的尾包由连接标记补齐.
		fmt.Fprintf(&out, "add rule %s cb_output ct direction original meta mark & %#x vmap @dispatch\n", nftTable, nftMask)
		fmt.Fprintf(&out, "add rule %s cb_output ct direction original ct mark & %#x vmap @dispatch\n", nftTable, nftMask)
		fmt.Fprintf(&out, "add rule %s cb_input ct direction reply ct mark & %#x vmap @dispatch\n", nftTable, nftMask)
	}
	exists, err := s.parse(table)
	if err != nil {
		return "", err
	}
	targets := map[uint32]bool{}
	for _, v := range nftTargets.FindAllStringSubmatch(table, -1) {
		n, err := strconv.ParseUint(v[1], 0, 32)
		if err != nil || fmt.Sprintf("%08x", n) != v[2] {
			return "", errNFTConflict
		}
		targets[uint32(n)] = true
	}
	for _, e := range s.Entries {
		mark := e.Mark
		if _, ok := exists[mark]; !ok {
			fmt.Fprintf(&out, "create chain %s m%08x\n", nftTable, mark)
			fmt.Fprintf(&out, "add rule %s m%08x ct direction original ct mark set ct mark & %#x | %#x counter packets 0 bytes %d comment \"up_%08x\"\n", nftTable, mark, ^nftMask, mark, e.Upload, mark)
			fmt.Fprintf(&out, "add rule %s m%08x ct direction reply counter packets 0 bytes %d comment \"down_%08x\"\n", nftTable, mark, e.Download, mark)
		}
		if !targets[mark] {
			fmt.Fprintf(&out, "add element %s dispatch { %#x : goto m%08x }\n", nftTable, mark, mark)
		}
		delete(targets, mark)
	}
	if len(targets) != 0 {
		return "", errNFTConflict
	}
	return out.String(), nil
}
