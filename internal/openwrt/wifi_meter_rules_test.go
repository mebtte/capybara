package openwrt

import (
	"os/exec"
	"strings"
	"testing"
)

func TestWiFiMeterRulesState(t *testing.T) {
	bin, err := exec.LookPath("ucode")
	if err != nil {
		t.Skip("requires ucode")
	}
	// 只保留现场读取和规则生成函数, 所有外部数据均来自测试.
	head, _, ok := strings.Cut(wifiMeterApply, "function meterQuery(")
	if !ok {
		t.Fatal("missing meter entry point")
	}
	const fake = `
let fs = {
    lstat: () => null, open: () => ({lock:() => true}),
    stat: () => null, readfile: dev => index(dev, "phy0-ap0") >= 0 ? "7\n" : null
};
let current = null;
let busMock = {call: name => name === "network.wireless" ? current : {interface:[
    {interface:"uplink", up:true, "ipv4-address":[{address:"198.51.100.1",mask:24}]},
    {interface:"lan", up:true, "ipv4-address":[{address:"192.0.2.1",mask:24}],
        "ipv6-prefix-assignment":[{address:"2001:db8::",mask:60}]}
]}};
let cfgMock = {load:() => true, foreach:function(pkg,kind,visit) {
    visit({name:"wan",network:["uplink"]});
}};
`
	head = strings.NewReplacer(`let fs = require("fs"),`, "let ",
		`require("ubus").connect(null, 2)`, "busMock", `require("uci").cursor()`, "cfgMock").Replace(head)
	if strings.Contains(head, "require(") || strings.Contains(head, "popen(") {
		t.Fatal("unexpected external dependency")
	}
	const check = `
if (length(keys(meterState().devices))) exit(2);
current = {radio0:{up:false,pending:true,interfaces:[
    {ifname:"phy0-ap0", config:{mode:"ap"}}, {config:{mode:"ap"}},
    {ifname:"phy0-sta0", config:{mode:"sta"}}
]}};
let s = meterState();
if (!s.pending || length(keys(s.devices)) !== 1 || s.devices[7] !== "phy0-ap0" ||
    index(s.networks.lan4, "198.51.100.1/32") < 0 || index(s.networks.lan4, "192.0.2.1/24") < 0 ||
    index(s.networks.lan6, "2001:db8::/60") < 0) exit(3);
let partial = meterAPs({radio0:{interfaces:[{config:{mode:"ap"}}]}}, () => null);
if (!partial.pending) exit(4);
let old = "chain cb_wifi_v1_0123456789abcdef0123456789abcdef {\n}\ncounter lan_down_8 {\n}\n";
if (meterBatch(old, partial, "") || index(meterBatch(old, s, ""), "destroy counter") >= 0) exit(5);
print("ok");
`
	program := fake + wifiMeterNetwork + wifiMeterRules + head
	cmd := exec.CommandContext(t.Context(), bin, "-")
	cmd.Stdin = strings.NewReader(program + check)
	if out, err := cmd.CombinedOutput(); err != nil || string(out) != "ok" {
		t.Fatalf("state: %v %s", err, out)
	}
	for _, invalid := range []string{
		`meterAPs({r:{interfaces:[{ifname:"bad name",config:{mode:"ap"}}]}}, () => 7);`,
		`meterAPs({r:{interfaces:[{ifname:"phy0",config:{mode:"ap"}},{ifname:"phy1",config:{mode:"ap"}}]}}, () => 7);`,
		`meterBatch("chain foreign {\n}", {devices:{}}, "");`,
	} {
		cmd := exec.CommandContext(t.Context(), bin, "-")
		cmd.Stdin = strings.NewReader(program + invalid)
		if out, err := cmd.CombinedOutput(); err == nil || len(out) != 0 {
			t.Fatalf("unexpected result: %s %v %s", invalid, err, out)
		}
	}
}
