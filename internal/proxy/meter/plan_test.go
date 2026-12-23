package meter

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const testID = "s0000000000000001"
const testMAC = "02:00:00:00:00:01"

func meterInput() input {
	const target = "smart-" + testID
	provider := object{"path": "./providers/" + testID + "-1234567890abcdef.yaml", "override": object{"additional-prefix": testID + ":", "routing-mark": 0}, "health-check": object{"lazy": true}}
	return input{Template: strings.Repeat("1", 64), Names: map[string]string{testID: "出站 A"}, Pairs: []string{testMAC + " . 192.168.1.42", testMAC + " . 2001:db8::1"},
		Config: object{
			"secret":          "test-secret",
			"proxy-groups":    []object{{"name": testID, "use": []string{"src-" + testID}}},
			"proxy-providers": object{"src-" + testID: provider},
			"rule-providers":  object{"ip": object{"proxy": testID}, "domain": object{"proxy": testID}},
			"rules":           []string{"SUB-RULE,(SRC-IP-CIDR,192.168.1.42/32)," + target, "SUB-RULE,(SRC-IP-CIDR,2001:db8::1/128)," + target, "MATCH,REJECT"},
			"sub-rules": object{target: []string{"RULE-SET,cn,DIRECT", "MATCH," + testID},
				"program-update": []string{"AND,((DST-PORT,443),(DOMAIN,github.com))," + testID, "MATCH,REJECT"},
				"dns-upstream":   []string{"SRC-IP-CIDR,127.0.0.2/32," + testID, "MATCH,REJECT"},
				"system-doh":     []string{"IN-USER," + testID + "," + testID, "MATCH,REJECT"}},
		}}
}

func testPlan(t *testing.T) *planner {
	t.Helper()
	data, _ := json.Marshal(meterInput())
	p, err := buildPlan(data)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestMeterPlan(t *testing.T) {
	p := testPlan(t)
	state := nftState{}
	marks, err := state.merge(p.bindings, true)
	if err != nil || len(marks) != 5 || len(p.Routes) != 4 {
		t.Fatal(marks, p.Routes, err)
	}
	p.apply(t.TempDir(), marks)
	if len(p.files("dir")) != 1 {
		t.Fatal("同一目标应共享选中节点文件")
	}
	for _, r := range p.Routes {
		file := p.providers[r.provider(testID)].(object)
		if file["type"] != "file" || file["health-check"] != nil || file["override"].(object)["routing-mark"] != marks[Key{r.Source, testID}] {
			t.Fatal(file)
		}
	}
	orig := p.providers["src-"+testID].(object)
	if orig["override"].(object)["routing-mark"] != marks[Key{"test", testID}] || orig["health-check"].(object)["lazy"] != true {
		t.Fatal(orig)
	}
	rules := p.config["rules"].([]any)
	for _, rule := range rules[:2] {
		if !strings.HasSuffix(rule.(string), "-020000000001") {
			t.Fatal(rule)
		}
	}
	own := p.config["sub-rules"].(object)["smart-"+testID+"-020000000001"].([]any)
	if own[0] != "RULE-SET,cn,DIRECT" || own[1] != "MATCH,meter-020000000001-"+testID || rules[2] != "MATCH,REJECT" {
		t.Fatal(rules, own)
	}
}

func TestMeterRejectsMismatchedSource(t *testing.T) {
	for _, mutate := range []func(*input){
		func(in *input) { in.Pairs = nil },
		func(in *input) { in.Pairs = append(in.Pairs, "02:00:00:00:00:02 . 192.168.1.42") },
		func(in *input) { in.Config["proxy-providers"].(object)["src-"+testID].(object)["path"] = "../secret" },
		func(in *input) { in.Config["proxy-groups"] = []object{{"name": "../outside"}} },
		func(in *input) { in.Template = "../other" },
	} {
		in := meterInput()
		mutate(&in)
		data, _ := json.Marshal(in)
		if _, err := buildPlan(data); err == nil {
			t.Fatal("接受无效来源或缓存路径")
		}
	}
}

func TestPickedNodeVersionAndEmpty(t *testing.T) {
	p := testPlan(t)
	root := t.TempDir()
	w := watcher{plan: p.plan, root: root, dir: root, selected: map[string]selection{}}
	cache := filepath.Join(root, "data", w.Caches[testID])
	if err := os.MkdirAll(filepath.Dir(cache), 0700); err != nil {
		t.Fatal(err)
	}
	file := w.Routes[0].file(root, w.Template, testID)
	live := groups{testID: {Now: testID + ":HK"}}
	for _, r := range w.Routes {
		live[r.Group] = struct{ Now string }{pickedPrefix + testID + ":HK"}
	}
	for _, pass := range []string{"password1", "password2"} {
		if err := publish(cache, []byte("proxies:\n  - name: HK\n    type: ss\n    password: "+pass)); err != nil {
			t.Fatal(err)
		}
		changes, retry, ok := w.picks(live)
		if !ok || len(retry) != 0 || len(changes) != 1 || !bytes.Contains(changes[file], []byte(pass)) {
			t.Fatal("同名节点凭据没有同步")
		}
		if next, _, _ := w.picks(live); len(next) != 0 {
			t.Fatal("重复发布节点")
		}
	}
	live[testID] = struct{ Now string }{"REJECT"}
	changes, _, ok := w.picks(live)
	if !ok || !bytes.Equal(changes[file], placeholder) {
		t.Fatal("空组应撤下旧节点")
	}
}
