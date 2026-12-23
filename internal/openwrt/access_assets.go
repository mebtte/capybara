package openwrt

import (
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"strconv"
	"strings"
)

const (
	AccessTablePath = "/etc/capybara-access-table.nft"
	accessInputPath = "/etc/capybara-access-input.nft"
	accessHookPath  = "/etc/hotplug.d/iface/94-capybara-access"
	AccessKeepPath  = "/lib/upgrade/keep.d/capybara-access"
	accessTable     = "chain capybara_access { counter drop; }\n"
	inputPrefix     = "tcp dport { 80, 443"
	inputSuffix     = " } jump capybara_access comment \"capybara-access-v1\"\n"
)

var AccessAssetPaths = []string{AccessTablePath, accessInputPath, accessHookPath, AccessKeepPath}
var accessKeep = strings.Join(AccessAssetPaths, "\n") + "\n"

//go:embed access/rules.uc
var managementRuleCode string

//go:embed access/ssh.uc
var sshRuleCode string

var accessRuleCode = managementRuleCode + wifiZoneSpec + sshRuleCode

//go:embed access/apply.uc
var accessApplyCode string

// 热插拔和防火墙重载均使用同一个系统脚本, 互斥锁覆盖读配置到 nft 原子提交.
var accessProgram = `let fs = require("fs"), cfg = require("uci").cursor();
let lockPath = "/var/run/capybara-access.lock";
let entry = fs.lstat(lockPath);
if (entry && entry.type !== "file") exit(1);
let lock = fs.open(lockPath, "a", 384);
if (!lock || !lock.lock("x")) exit(1);
` + wifiPolicyCode + accessRuleCode + accessApplyCode

var accessShell = `#!/bin/sh
# capybara-access-v5
(
    /usr/bin/ucode - <<'CAPYBARA_ACCESS'
let checkOnly = false;
` + accessProgram + `
CAPYBARA_ACCESS
) || logger -t capybara-access 'Failed to apply management access or WiFi limits'
`

var accessHook = accessShell + wifiMeterShell

// 试运行通过 nft -c 校验同一份脚本, 真正完成预检后才输出成功值.
var accessPreflight = "let checkOnly = true;\n" + accessProgram + "\nprint(true);"

func accessInput(ports string) string {
	return "tcp dport { " + strings.ReplaceAll(ports, " ", ", ") + inputSuffix
}

func accessFiles(ports string) map[string]string {
	return map[string]string{
		AccessTablePath: accessTable, accessInputPath: accessInput(ports),
		accessHookPath: accessHook, AccessKeepPath: accessKeep,
	}
}

// 迁移仅接受发布过的完整脚本字节. 试运行按对应版本核对内核中的规则.
func legacyAccessDeny(content []byte) string {
	sum := sha256.Sum256(content)
	switch hex.EncodeToString(sum[:]) {
	case "a3b09d9a7a53b7224480732e8952c5671c6e0d19d601b194969f8497c624b80b":
		return `drop comment "cb-deny"`
	case "7afd96a8221b9f6c585a47c1e011b66a89a35cc2c00de627536a83bd2f74c1eb":
		return `drop comment "cb-deny-v2"`
	case "2e95e4bb0905768be71cec7f6550e4cba13f839dfaed37cc352a2f214a89315a":
		return `drop comment "cb-deny-v3"`
	case "09618fc26848cf731fdb299cc801751494c355453844ca3a77871a76adf36a6d":
		return `drop comment "cb-deny-v4"`
	}
	return ""
}

// 安装和更新时核对内置访问规则及管理端口, 保护管理员自行修改的文件.
func ValidAccessAsset(path string, content []byte) bool {
	if path == AccessKeepPath {
		return string(content) == accessKeep || string(content) == hookKeep(accessKeep)
	}
	if path != accessInputPath {
		expected, ok := accessFiles("80 443")[path]
		return ok && expected == string(content)
	}
	s := string(content)
	if s == accessInput("80 443") {
		return true
	}
	port := strings.TrimSuffix(strings.TrimPrefix(s, inputPrefix+", "), inputSuffix)
	n, err := strconv.ParseUint(port, 10, 16)
	return err == nil && n != 0 && n != 80 && n != 443 && s == accessInput("80 443 "+strconv.Itoa(int(n)))
}
