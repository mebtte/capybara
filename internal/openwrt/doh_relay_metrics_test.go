package openwrt

import (
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"capybara/internal/dnsstats/model"
	"capybara/internal/doh"
)

// 使用私有套接字模拟多个时点. 测试根目录隔离 dnsmasq, 等效于原生计数缺失.
func TestDoHRelaySampling(t *testing.T) {
	// Darwin 的 Unix 套接字路径长度有限. 服务脚本链接仍按绝对路径校验.
	t.Setenv("TMPDIR", "/tmp")
	f := newDoHFixture(t, false)
	f.SetDoHProxy(&dohOutletFixture{})
	cmd := dohProxyCommand(f.status("disabled"), dohSubscription, true)
	cmd.Config.Providers = append(cmd.Config.Providers, doh.Provider{
		Name: "备用", URL: "https://second.example/dns-query", Target: dohGroup, Bootstrap: []string{},
	})
	if err := f.ApplyDoH(t.Context(), cmd); err != nil {
		t.Fatal(err)
	}
	path := f.dohPath(dohStatsSocket)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if err := os.Chmod(path, 0600); err != nil {
		t.Fatal(err)
	}
	generation := Revision(cmd.Config)
	publish := func(epoch string, a, b model.DoHCounter) {
		go func() {
			if conn, err := l.Accept(); err == nil {
				defer conn.Close()
				json.NewEncoder(conn).Encode(model.RelayStats{
					Generation: generation, Epoch: epoch, Counters: []model.DoHCounter{a, b},
				})
			}
		}()
	}
	publish("one", model.DoHCounter{Queries: 3, Errors: 2}, model.DoHCounter{})
	s := f.status("running")
	r := s.Health.Results
	if s.StatsUpdate || r[0].Queries == nil || *r[0].Queries != 3 || *r[0].Errors != 2 ||
		r[1].Queries == nil || *r[1].Queries != 0 || *r[1].Errors != 0 {
		t.Fatal(s, r)
	}
	var state model.DoHState
	sample := func(at int64, covered bool, requests, failures uint64) {
		t.Helper()
		h := doh.Health{Generation: generation, State: "running", CheckedAt: at - 5, ChangedAt: 500,
			Results: []doh.Result{{LatencyMs: 10}, {LatencyMs: 20}}}
		body, _ := json.Marshal(h)
		f.write(dohHealth, string(body))
		next, rows, err := f.SampleDoH(t.Context(), time.Unix(at, 0), state)
		if err != nil || len(rows) != 1 || rows[0].Checks != 1 || rows[0].Healthy != 1 ||
			rows[0].Upstream != covered || rows[0].Requests != requests || rows[0].Failures != failures {
			t.Fatalf("at %d: %+v %v", at, rows, err)
		}
		state = next
	}
	publish("one", model.DoHCounter{Queries: 3, Errors: 2}, model.DoHCounter{})
	sample(600, false, 0, 0)
	publish("one", model.DoHCounter{Queries: 5, Errors: 3}, model.DoHCounter{Queries: 7})
	sample(660, true, 9, 1)
	// 重启后即使新累计值大于原值, 也必须从下一轮开始计算差值.
	publish("two", model.DoHCounter{Queries: 50, Errors: 3}, model.DoHCounter{Queries: 9})
	sample(720, false, 0, 0)
	publish("two", model.DoHCounter{Queries: 50, Errors: 3}, model.DoHCounter{Queries: 9})
	sample(780, true, 0, 0)
	l.Close()
	sample(840, false, 0, 0)
}

func TestDoHRelayMetricsIsolation(t *testing.T) {
	s := dohSettings{Config: doh.Default(), Generation: "one"}
	s.Providers = s.Providers[:2]
	s.Providers[1].Target = dohGroup
	results := make([]doh.Result, 2)
	applyDoHMetrics([]string{"127.0.0.1#19553 70 3"}, s.Providers, results)
	stats := model.RelayStats{Generation: "old", Epoch: "start", Counters: []model.DoHCounter{{}, {Queries: 8, Errors: 1}}}
	if applyRelayStats(s, results, stats) != "" || results[1].Queries != nil {
		t.Fatal("旧版本计数串入新配置")
	}
	stats.Generation = s.Generation
	if applyRelayStats(s, results, stats) != stats.Epoch || *results[0].Queries != 70 || *results[1].Queries != 8 {
		t.Fatal(results)
	}
	results = make([]doh.Result, 2)
	applyRelayStats(s, results, stats)
	if results[0].Queries != nil || results[0].Errors != nil {
		t.Fatal("缺失的直连计数应保留空值")
	}
	// 旧脚本的探测也从默认回环地址发出, 更新前隔离其计数.
	f := newDoHFixture(t, false)
	s.Assets = map[string]string{dohMonitor: "bb57d7992eff842190e0d5be32fc473a"}
	if epoch, update := f.upstreamMetrics(t.Context(), s, results); epoch != "" || !update || results[1].Queries != nil {
		t.Fatal(epoch, update, results)
	}
}
