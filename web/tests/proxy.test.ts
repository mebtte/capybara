import { strict as assert } from "node:assert";
import { test } from "node:test";
import { changeProxy, loadProxy } from "../src/api/proxy.ts";
import { SessionError } from "../src/api/session.ts";
import { currentNode, inventory, memberKey } from "../src/proxy/model.ts";
import { ruleAddress } from "../src/proxy/ruleAddress.ts";
import { visibleRules } from "../src/proxy/ruleRows.ts";
import { groupRows, subscriptionRows } from "../src/proxy/nodeRows.ts";
import { proxyState } from "./proxyFixture.ts";

test("节点列表区分同名来源, 只合并跨组重复成员, 故障转移按配置顺序标出当前节点", () => {
  const state = proxyState();
  const [a, b] = state.subscriptions;
  const [work] = state.groups;
  state.groups.push({ ...work, name: "备用", id: "g2", members: [work.members[1]] });
  assert.deepEqual(subscriptionRows(state).map(row => row.source), [a.name, a.name, b.name, b.name]);
  assert.deepEqual(subscriptionRows(state, a).map(row => row.status), a.nodes);
  assert.deepEqual(groupRows(state).map(row => row.groups), [["工作"], ["工作", "备用"], ["已失效"]]);
  work.members.reverse();
  const [first, second] = groupRows(state, work);
  assert.deepEqual([first.source, second.source], [b.name, a.name]);
  assert.deepEqual([first.current, second.current], [true, false]);
  assert.deepEqual([first.status, second.status], [b.nodes[0], a.nodes[0]]);
});

test("分组列表区分已移除和待核对, 停用时保留成员并清除当前标记", () => {
  const state = proxyState();
  const [work, empty] = state.groups;
  const [a] = state.subscriptions;
  assert.equal(groupRows(state, empty)[0].status, "removed");
  a.nodes = [];
  a.error = "更新失败";
  assert.equal(groupRows(state, work)[0].status, "pending");
  state.service.running = false;
  const rows = groupRows(state, work);
  assert.equal(rows.length, 2);
  assert.ok(rows.every(row => !row.current && row.status === "pending"));
});

test("跨订阅同名节点单独识别, 节点故障和订阅移除采用不同的回退方式", () => {
  const state = proxyState();
  const [work, empty] = state.groups;
  assert.equal(new Set(work.members.map(memberKey)).size, 2);
  assert.deepEqual(currentNode(work, state.subscriptions), { name: "香港 01", source: "订阅 B" });
  assert.equal(inventory(state).empty(empty), true);
  state.subscriptions.forEach(sub => sub.nodes[0].alive = false);
  assert.equal(inventory(state).empty(work), false);
  state.subscriptions.forEach(sub => sub.nodes = []);
  assert.equal(inventory(state).empty(work), true);
  state.service.running = false;
  assert.equal(inventory(state).empty(work), false);
  state.service.running = true;
  state.subscriptions[0].error = "暂时无法读取订阅";
  assert.equal(inventory(state).empty(work), false);
  state.subscriptions[0].nodes = [{ name: "香港 01", alive: true, delay: 38 }];
  assert.equal(inventory(state).empty(work), false);
});

test("单条分流规则校验域名, IP 和 CIDR, 拒绝多条或无效输入", () => {
  assert.equal(ruleAddress(" Example.ORG. "), "example.org");
  assert.equal(ruleAddress("203.0.113.1/32"), "203.0.113.1");
  assert.equal(ruleAddress("2001:db8:0::1/128"), "2001:db8::1");
  assert.equal(ruleAddress("2001:db8::/48"), "2001:db8::/48");
  for (const input of ["", "a.org\nb.org", "https://a.org", "a.org/32", "1.1.1.1/33", "::/129", "::/08", "::/0/1"]) {
    assert.equal(ruleAddress(input), "", input);
  }
});

test("自定义规则组合筛选保留顺序, 匹配地址或备注并保留原值", () => {
  const rules = proxyState().rules;
  rules.direct = ["constructor", "a.test", "192.0.2.0/24"];
  rules.proxy = ["api.test", "2001:db8::1"];
  rules.remarks = { "api.test": "Team 站点", "192.0.2.0/24": "Team 网络" };
  const matches = visibleRules(rules, "all", " teaM ");
  assert.deepEqual(matches.all, [
    { mode: "direct", value: "192.0.2.0/24", remark: "Team 网络" },
    { mode: "proxy", value: "api.test", remark: "Team 站点" },
  ]);
  assert.deepEqual(matches.direct, [matches.all[0]]);
  assert.deepEqual(matches.proxy, [matches.all[1]]);
  assert.deepEqual(visibleRules(rules, "domain", "constructor").direct, [{ mode: "direct", value: "constructor" }]);
  assert.deepEqual(visibleRules(rules, "ip", "DB8").proxy, [{ mode: "proxy", value: "2001:db8::1" }]);
  assert.deepEqual(visibleRules(rules, "cidr", "站点"), { all: [], direct: [], proxy: [] });
});

test("规则备注按 Unicode 字符计数并核对所属地址", async t => {
  const state = proxyState();
  const address = state.rules.direct[0];
  const limit = "🌏".repeat(128);
  state.rules.remarks = { [address]: limit };
  const api = t.mock.method(globalThis, "fetch", async () => Response.json(state));
  assert.deepEqual(await loadProxy(), state);
  for (const remarks of [null, [], { "gone.test": "已删除" }, { [address]: 1 },
    { [address]: "两\n行" }, { [address]: limit + "字" }]) {
    api.mock.mockImplementation(() => Response.json({ ...state, rules: { ...state.rules, remarks } }));
    await assert.rejects(loadProxy(), /响应异常/);
  }
});

test("代理配置和手动上传均按同源接口和原版本请求, 文件原样上传", async t => {
  const state = proxyState();
  const command = { action: "device", revision: "", mac: "02:12:34:56:78:9a", mode: "global", target: "g0" } as const;
  const file = new File(["example"], "example.gz");
  const api = t.mock.method(globalThis, "fetch", async (url: string, init: RequestInit) => {
    assert.equal(init.method, "POST");
    assert.equal(init.mode, "same-origin");
    assert.equal(init.redirect, "error");
    const headers = new Headers(init.headers);
    assert.equal(headers.get("X-Capybara-Request"), "1");
    if (url.endsWith("/proxy")) assert.deepEqual(JSON.parse(String(init.body)), command);
    else {
      assert.equal(url, "/api/session/proxy/upload?revision=" + state.service.revision);
      assert.equal(headers.get("Content-Type"), "application/octet-stream");
      assert.equal(init.body, file);
    }
    return Response.json(state);
  });
  assert.deepEqual(await changeProxy(command), state);
  assert.deepEqual(await changeProxy({ action: "upload", revision: state.service.revision, file }), state);
  assert.equal(api.mock.callCount(), 2);
});

test("规则库更新出口接受直连和已有出口, 保存与手动更新使用独立版本", async t => {
  const state = proxyState();
  const api = t.mock.method(globalThis, "fetch", async () => Response.json(state));
  for (const target of ["", "s0", "g0"]) {
    state.rules.updateTarget = target;
    assert.deepEqual(await loadProxy(), state);
  }
  const revision = state.rules.updateRevision;
  for (const command of [{ action: "rule-update-target", revision, target: "g0" }, { action: "refresh-rules", revision }] as const) {
    await changeProxy(command);
    const [url, init] = api.mock.calls.at(-1)!.arguments;
    assert.equal(url, "/api/session/proxy");
    assert.equal(init.mode, "same-origin");
    assert.deepEqual(JSON.parse(init.body), command);
  }
  for (const invalid of [{ updateRevision: "bad" }, { updateTarget: "gone" }, { updateTarget: null }]) {
    api.mock.mockImplementation(() => Response.json({ ...state, rules: { ...state.rules, ...invalid } }));
    await assert.rejects(loadProxy(), /响应异常/);
  }
});

test("订阅周期只接受 1, 12, 24 小时和手动更新", async t => {
  const state = proxyState();
  const sub = state.subscriptions[0];
  const api = t.mock.method(globalThis, "fetch", async () => Response.json(state));
  for (const hours of [1, 12, 24, 0] as const) {
    sub.updateHours = hours;
    sub.autoUpdate = hours > 0;
    assert.equal((await loadProxy())?.subscriptions[0].updateHours, hours);
  }
  for (const updateHours of [-1, 6, 12, "1", null, undefined]) {
    api.mock.mockImplementation(() => Response.json({ ...state, subscriptions: [{ ...sub, updateHours, autoUpdate: false }] }));
    await assert.rejects(loadProxy(), /响应异常/);
  }
});

test("下载进度接受从零到完整包的字节数, 拒绝越界和错误类型", async t => {
  const state = proxyState();
  const api = t.mock.method(globalThis, "fetch", async () => Response.json(state));
  for (const downloaded of [undefined, 0, state.service.size]) {
    state.task = { state: "running", action: "install", downloaded };
    assert.equal((await loadProxy())?.task.downloaded, downloaded);
  }
  for (const downloaded of [-1, state.service.size + 1, 0.5, "100", null]) {
    api.mock.mockImplementation(() => Response.json({ ...state, task: { ...state.task, downloaded } }));
    await assert.rejects(loadProxy(), /响应异常/);
  }
});

test("内核检查与更新仅提交动作和对应的版本, 手动下载链接与安装目标一致", async t => {
  const state = proxyState();
  const { service } = state;
  service.packageRevision = "b".repeat(32);
  service.latest = service.recommended;
  const api = t.mock.method(globalThis, "fetch", async () => Response.json(state, { status: 202 }));
  const commands = [
    { action: "check-update", revision: service.revision },
    { action: "update", revision: service.packageRevision },
  ] as const;
  for (const command of commands) assert.deepEqual(await changeProxy(command), state);
  for (const [i, { arguments: [url, init] }] of api.mock.calls.entries()) {
    assert.equal(url, "/api/session/proxy");
    assert.equal(init.method, "POST");
    assert.equal(init.mode, "same-origin");
    assert.deepEqual(JSON.parse(init.body), commands[i]);
  }
  for (const invalid of [{ packageRevision: "short" }, { latest: "v2.0.0-rc" }, { recommended: "v1.20.0" },
    { downloadUrl: service.downloadUrl.replace("arm64", "amd64") }]) {
    api.mock.mockImplementation(() => Response.json({ ...state, service: { ...service, ...invalid } }));
    await assert.rejects(loadProxy(), /响应异常/);
  }
});

test("校验代理版本和手动下载地址, 接受空列表, 提示会话过期和冲突", async t => {
  const state = proxyState();
  const api = t.mock.method(globalThis, "fetch", async () => Response.json({ ...state, devices: null }));
  assert.deepEqual(await loadProxy(), state);
  for (const data of [null, { ...state, devices: [{}] }, { ...state, groups: [{}] },
    { ...state, subscriptions: [{ ...state.subscriptions[0], nodes: [null] }] },
    { ...state, service: { ...state.service, downloadUrl: "https://example.org/file" } }]) {
    api.mock.mockImplementation(() => Response.json(data));
    await assert.rejects(loadProxy(), /响应异常/);
  }
  api.mock.mockImplementation(() => new Response(null, { status: 401 }));
  assert.equal(await loadProxy(), null);
  api.mock.mockImplementation(() => new Response(null, { status: 412 }));
  await assert.rejects(changeProxy({ action: "start", revision: "a".repeat(32) }),
    (cause: unknown) => cause instanceof SessionError && cause.status === 412);
});
