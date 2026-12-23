package runtime

import (
	"encoding/json"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"capybara/internal/proxy/assets"
)

// 模拟来自 netifd 的热点, 混合出口和租约. 仅使用独立的配置样本.
func TestNativeDNSNetworks(t *testing.T) {
	if _, err := exec.LookPath("ucode"); err != nil {
		t.Skip("requires ucode")
	}
	script := `
let fs={readfile:()=>null,stat:()=>null};
let entries=[
 {kind:"zone",name:"lan",network:["lan"]},
 {kind:"zone",name:"wan",network:["uplink"]},
 {kind:"zone",name:"cbw01234567",network:["cbw01234567"]},
 {kind:"zone",name:"cbw12345678",network:["cbw12345678"]},
 {kind:"zone",name:"cbw23456789",network:["cbw23456789"]},
 {kind:"dnsmasq",domain:"intranet",server:["/corp.example/192.0.2.3"]},
 {kind:"domain",".type":"domain",name:"my.example"}
];
let fixture={load:()=>true,foreach:function(pkg,kind,cb) {
    for(let item in entries) if (!kind || item.kind === kind) cb(item);
}};
let devices=[
 {interface:"lan",device:"br-lan",proto:"static",up:true},
 {interface:"cbw01234567",device:"br-cbw01234567",proto:"static",up:true},
 {interface:"cbw12345678",device:"br-cbw12345678",proto:"static",up:true},
 {interface:"cbw23456789",device:"br-cbw23456789",proto:"static",up:true,route:[{mask:0}]},
 {interface:"uplink",device:"br-cbw12345678",up:true}
];
` + assets.LocalDNS + "\n" + strings.NewReplacer(
		`require("uci").cursor()`, "fixture",
		`require("ubus").connect(null,2)?.call("network.interface","dump",{})?.interface`, "devices",
	).Replace(network)
	cmd := exec.CommandContext(t.Context(), "ucode", "-")
	cmd.Stdin = strings.NewReader(script)
	out, err := cmd.CombinedOutput()
	var got struct{ Ports, Local []string }
	if err != nil || json.Unmarshal(out, &got) != nil || !slices.Equal(got.Ports, []string{"br-cbw01234567", "br-lan"}) || !slices.Contains(got.Local, "+.corp.example") || !slices.Contains(got.Local, "my.example") {
		t.Fatal(string(out), err)
	}
}
