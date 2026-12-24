import { strict as assert } from "node:assert";
import { test, type TestContext } from "node:test";
import { setImmediate } from "node:timers/promises";
import { SessionError } from "../src/api/session.ts";
import { updateError, updateStatus, type UpdateStatus } from "../src/api/update.ts";
import { followUpdate } from "../src/settings/followUpdate.ts";

const idle = { current: "1.2.9", state: "idle", supported: true };
const release = { ...idle, latest: "1.2.10", state: "available", size: 100 };
const restart = { action: "restart", version: release.latest } as const;
const lowSpace = {
  ...release, state: "failed", reason: "space", requestId: "1234567890abcdef",
  space: { target: "shared", requiredBytes: 16 * 1024 ** 2, availableBytes: 0 },
};

test("更新中断后读取原版本及自动恢复提示", async t => {
  const status = { ...idle, state: "failed", reason: "rollback" };
  t.mock.method(globalThis, "fetch", async () => Response.json(status));
  const result = await updateStatus();
  assert.ok(result);
  assert.equal(result.current, idle.current);
  assert.match(updateError(result), /已自动恢复原版本/);
});

test("版本不兼容时提示 30 个正式版的升级范围和分步升级方法", async t => {
  const failed = { ...idle, state: "failed", reason: "incompatible", requestId: "1234567890abcdef" };
  const api = t.mock.method(globalThis, "fetch", async () => Response.json({ ...failed, latest: "1.2.40" }));
  assert.match(updateError((await updateStatus())!), /版本不兼容.*1\.2\.40.*最近 30 个正式版.*中间版本.*1234567890abcdef/);
  api.mock.mockImplementation(() => Response.json(failed));
  assert.match(updateError((await updateStatus())!), /版本不兼容.*目标版本.*最近 30 个正式版/);
  api.mock.mockImplementation(() => Response.json({ ...release, reason: "incompatible" }));
  await assert.rejects(updateStatus(), SessionError);
});

test("同名文件被替换时提示先核对文件", async t => {
  const status = { ...idle, state: "failed", reason: "conflict" };
  t.mock.method(globalThis, "fetch", async () => Response.json(status));
  const result = await updateStatus();
  assert.ok(result);
  assert.match(updateError(result), /已保留.*核对.*重新检查更新/);
});

test("空间不足时显示对应分区, 所需和可用容量, 清理建议及请求编号", async t => {
  const api = t.mock.method(globalThis, "fetch", async () => Response.json(lowSpace));
  for (const [target, label] of [["shared", "路由器"], ["program", "程序分区"], ["database", "数据库分区"]]) {
    api.mock.mockImplementation(() => Response.json({ ...lowSpace, space: { ...lowSpace.space, target } }));
    const status = await updateStatus();
    assert.ok(status);
    const error = updateError(status);
    assert.ok(error.startsWith(label));
    assert.match(error, /需要 16 MiB, 检查时可用 0 B.*清理.*重新检查更新.*1234567890abcdef/);
  }
  // 只差一个字节时, 两侧数值仍可分辨.
  const space = { ...lowSpace.space, requiredBytes: 1024 ** 2 + 1, availableBytes: 1024 ** 2 };
  api.mock.mockImplementation(() => Response.json({ ...lowSpace, space }));
  const status = await updateStatus();
  assert.ok(status);
  assert.match(updateError(status), /需要 1\.01 MiB, 检查时可用 1 MiB/);
});

test("拒绝非法分区, 缺失或无效容量及与更新状态不匹配的容量", async t => {
  const api = t.mock.method(globalThis, "fetch", async () => Response.json(idle));
  const { space } = lowSpace;
  for (const data of [
    { ...idle, space }, { ...lowSpace, state: "ready" }, { ...lowSpace, reason: "storage" },
    { ...lowSpace, space: null }, { ...lowSpace, space: undefined },
    ...[{ target: "constructor" }, { target: ["program"] }, { requiredBytes: "100" },
      { requiredBytes: 0 }, { requiredBytes: 2 ** 53 }, { availableBytes: -1 },
      { availableBytes: space.requiredBytes }, { availableBytes: 1.5 }, { availableBytes: undefined }]
      .map(fields => ({ ...lowSpace, space: { ...space, ...fields } })),
  ]) {
    api.mock.mockImplementation(() => Response.json(data));
    await assert.rejects(updateStatus(), SessionError);
  }
});

test("查询只读取本机状态, 检查, 下载和重启只发送指定动作及版本", async t => {
  const signal = new AbortController().signal;
  const sent: unknown[] = [];
  t.mock.method(globalThis, "fetch", async (url: string, init: RequestInit) => {
    assert.equal(url, "/api/session/update");
    assert.equal(init.mode, "same-origin");
    assert.equal(init.redirect, "error");
    if (init.method === "GET") {
      assert.equal(init.signal, signal);
      assert.equal(init.body, undefined);
      return Response.json({ ...idle, current: "", supported: false });
    }
    assert.equal(init.method, "POST");
    assert.equal(new Headers(init.headers).get("X-Capybara-Request"), "1");
    sent.push(JSON.parse(init.body as string));
    return Response.json(release, { status: 202 });
  });
  assert.deepEqual(await updateStatus(undefined, signal), { ...idle, current: "", supported: false });
  const download = { action: "download", version: release.latest, url: "https://example.org" } as const;
  await updateStatus({ action: "check" });
  await updateStatus(download);
  await updateStatus(restart);
  await assert.rejects(updateStatus({ action: "restart", version: "latest" }), SessionError);
  assert.deepEqual(sent, [{ action: "check" }, { action: "download", version: release.latest }, restart]);
});

test("检查和下载各自提交看到的出口, 直连兼容旧服务, 重启仅确认版本", async t => {
  const api = t.mock.method(globalThis, "fetch", async () => Response.json(release, { status: 202 }));
  const check = { action: "check", target: "s0123456789abcdef" } as const;
  const download = { action: "download", version: release.latest, target: "g0123456789abcdef" } as const;
  const extra = { url: "https://example.org", password: "private" };
  await updateStatus({ ...check, ...extra });
  await updateStatus({ ...download, ...extra });
  await updateStatus({ action: "check", target: "" });
  const local = { ...restart, target: check.target };
  await updateStatus(local);
  assert.deepEqual(api.mock.calls.map(call => JSON.parse(call.arguments[1].body)), [check, download, { action: "check" }, restart]);
  api.mock.mockImplementation(() => new Response(null, { status: 424 }));
  await assert.rejects(updateStatus(check), /更新出口不可用.*Mihomo/);
  api.mock.mockImplementation(() => Response.json({ ...idle, state: "failed", reason: "proxy" }));
  assert.match(updateError((await updateStatus())!), /更新出口不可用.*更换出口/);
});

test("校验更新状态, 版本, 下载字节数及失败原因, 仅展示安全的请求编号", async t => {
  const api = t.mock.method(globalThis, "fetch", async () => Response.json(idle));
  for (const data of [null, {}, { ...idle, state: "unknown" }, { ...idle, state: "available" },
    { ...release, latest: "x/y" }, { ...release, supported: 1 }, { ...release, size: -1 },
    { ...release, downloaded: "10" }, { ...release, downloaded: 101 }, { ...idle, state: "failed" },
    { ...idle, state: "failed", reason: "constructor" }]) {
    api.mock.mockImplementation(() => Response.json(data));
    await assert.rejects(updateStatus(), SessionError);
  }
  const failed = { ...idle, state: "failed", reason: "verification" };
  for (const requestId of ["1234567890abcdef", "internal"]) {
    api.mock.mockImplementation(() => Response.json({ ...failed, requestId }));
    const result = await updateStatus();
    assert.ok(result);
    assert.match(updateError(result), /校验失败/);
    assert.equal(updateError(result).includes(requestId), requestId.length === 16);
  }
  await assert.rejects(updateStatus({ action: "check" }), SessionError);
  api.mock.mockImplementation(() => new Response(null, { status: 401 }));
  assert.equal(await updateStatus(), null);
  assert.equal(await updateStatus(restart), null);
});

function watch(t: TestContext) {
  t.mock.timers.enable({ apis: ["setTimeout"] });
  const api = t.mock.method(globalThis, "fetch", async () => Response.json(idle));
  const { signal } = new AbortController();
  const states: string[] = [];
  const report = (status: UpdateStatus) => states.push(status.state);
  async function tick(ms = 2000) {
    await setImmediate();
    t.mock.timers.tick(ms);
  }
  return { api, signal, report, states, tick };
}

test("重新进入页面接续下载进度, 校验完成后等待用户确认重启", async t => {
  const { api, signal, report, states, tick } = watch(t);
  api.mock.mockImplementationOnce(() => Response.json({ ...release, state: "downloading", downloaded: 50 }));
  api.mock.mockImplementationOnce(() => Response.json({ ...release, state: "ready", downloaded: 100 }), 1);
  const pending = followUpdate(undefined, signal, report);
  await tick(1000);
  assert.equal(await pending, "done");
  assert.deepEqual(states, ["downloading", "ready"]);
  assert.deepEqual(api.mock.calls.map(call => call.arguments[1].method), ["GET", "GET"]);
});

test("下载或重启前空间不足时停止轮询, 保留错误提示并允许重新检查", async t => {
  const { api, signal, states, report, tick } = watch(t);
  for (const [i, command] of ([{ action: "download", version: release.latest }, restart] as const).entries()) {
    const state = command.action === "download" ? "downloading" : "restarting";
    api.mock.mockImplementationOnce(() => Response.json({ ...release, state }, { status: 202 }), i * 3);
    api.mock.mockImplementationOnce(() => Response.json(lowSpace), i * 3 + 1);
    api.mock.mockImplementationOnce(() => Response.json(release, { status: 202 }), i * 3 + 2);
    const pending = followUpdate(command, signal, report);
    await tick();
    assert.equal(await pending, "done");
    assert.equal(await followUpdate({ action: "check" }, signal, report), "done");
    assert.deepEqual(states.splice(0), [state, "failed", "available"]);
  }
  assert.deepEqual(api.mock.calls.map(call => call.arguments[1].method), ["POST", "GET", "POST", "POST", "GET", "POST"]);
});

test("重启时短暂断线和代理错误只重试读取, 核对运行版本后才刷新", async t => {
  const { api, signal, report, states, tick } = watch(t);
  api.mock.mockImplementationOnce(() => { throw new TypeError("connection reset"); });
  api.mock.mockImplementationOnce(() => Response.json({ ...release, state: "restarting" }), 1);
  api.mock.mockImplementationOnce(() => new Response(null, { status: 502 }), 2);
  api.mock.mockImplementationOnce(() => Response.json({ ...idle, current: release.latest }), 3);
  const pending = followUpdate(restart, signal, report);
  await tick();
  await tick();
  await tick();
  assert.equal(await pending, "updated");
  assert.deepEqual(states, ["restarting", "idle"]);
  assert.deepEqual(api.mock.calls.map(call => call.arguments[1].method), ["POST", "GET", "GET", "GET"]);
});

test("重启遇到冲突直接提示, 重连后仍为旧版时报告更新失败", async t => {
  const { api, signal, report, tick } = watch(t);
  api.mock.mockImplementationOnce(() => new Response(null, { status: 409 }));
  await assert.rejects(followUpdate(restart, signal, report), /状态已变更/);
  api.mock.mockImplementationOnce(() => Response.json({ ...release, state: "restarting" }, { status: 202 }), 1);
  const pending = followUpdate(restart, signal, report);
  await tick();
  assert.equal(await pending, "previous");
});
