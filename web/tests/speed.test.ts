import { strict as assert } from "node:assert";
import { test } from "node:test";
import { runSpeedTest, type BandwidthSample, type SpeedProgress } from "../src/api/speed.ts";

const binary = "application/octet-stream";
const block = new Uint8Array(16 * 1024 * 1024);
const empty = () => new Response(null, { status: 204 });
const run = () => runSpeedTest(new AbortController().signal, () => {});

// 测试只用两个共享缓冲区视图模拟流, 即使测到总量上限也只分配一个分块.
function stream(bytes: number) {
  return new Response(new ReadableStream({
    start(controller) {
      const half = Math.floor(bytes / 2);
      controller.enqueue(block.subarray(0, half));
      controller.enqueue(block.subarray(half, bytes));
      controller.close();
    },
  }), { headers: { "Content-Type": binary } });
}

function size(url: string) {
  assert.match(url, /^\/api\/session\/speed\?bytes=(0|[1-9]\d*)$/);
  const bytes = Number(url.split("=")[1]);
  assert.ok(bytes <= block.length);
  return bytes;
}

test("同源测速排除预热, 取延迟中位数和相邻采样波动, 按实际字节和耗时计算双向 Mbps", async t => {
  let now = 0;
  const pings = [200, 7, 40, 5, 9, 4, 6, 10];
  const measured = [0, 0];
  const blocks = [0, 0];
  let buffer: ArrayBufferLike | undefined;
  t.mock.method(performance, "now", () => now);
  t.mock.method(globalThis, "fetch", async (url: string, init: RequestInit) => {
    const n = size(url);
    const headers = new Headers(init.headers);
    assert.equal(headers.get("X-Capybara-Request"), "1");
    assert.equal(init.mode, "same-origin");
    assert.equal(init.cache, "no-store");
    assert.equal(init.redirect, "error");
    assert.ok(init.signal instanceof AbortSignal);
    const i = init.method === "POST" ? 1 : 0;
    if (i) {
      assert.ok(n > 0 && init.body instanceof Uint8Array);
      assert.equal(headers.get("Content-Type"), binary);
      assert.equal(init.body.byteLength, n);
      buffer ??= init.body.buffer;
      assert.equal(init.body.buffer, buffer);
    } else {
      assert.equal(init.method, "GET");
      assert.equal(init.body, undefined);
    }
    if (!n) {
      now += pings.shift()!;
      return empty();
    }
    // 首块特意放慢, 之后下载固定 4 Mbps, 上传固定 8 Mbps.
    const elapsed = n / (i ? 1000 : 500);
    if (blocks[i]++ === 0) now += 500;
    else {
      now += elapsed;
      measured[i] += elapsed;
    }
    return i ? empty() : stream(n);
  });
  const samples: SpeedProgress[] = [];
  const points: BandwidthSample[] = [];
  const result = await runSpeedTest(new AbortController().signal, (sample, point) => {
    samples.push(sample);
    if (point) points.push(point);
  });
  assert.equal(result?.phase, "done");
  assert.equal(result.progress, 1);
  assert.equal(result.latency, 7);
  // 预热耗时 200 ms. 后续 7 次 RTT 的相邻绝对差依次为 33, 35, 4, 5, 2, 4 ms.
  assert.deepEqual(samples.filter(s => s.phase === "latency").map(s => s.jitter),
    [null, null, 33, 68 / 2, 72 / 3, 77 / 4, 79 / 5, 83 / 6]);
  assert.equal(result.jitter, 83 / 6);
  assert.ok(result.download !== null && Math.abs(result.download - 4) < 1e-9);
  assert.ok(result.upload !== null && Math.abs(result.upload - 8) < 1e-9);
  assert.deepEqual(samples.at(-1), result);
  assert.deepEqual([...new Set(samples.map(s => s.phase))], ["latency", "download", "upload", "done"]);
  assert.equal(samples[0].progress, 0);
  assert.ok(samples.every((s, i) => s.progress >= (samples[i - 1]?.progress ?? 0) && s.progress <= 1));
  for (const phase of ["download", "upload"] as const) {
    // 两个方向从各自预热完成时开始计时, 曲线末点与结果使用同一批数据.
    const line = points.filter(p => p.direction === phase);
    assert.ok(line.length > 1);
    assert.deepEqual(line.map(p => p.mbps), samples.filter(s => s.phase === phase && s[phase] !== null).map(s => s[phase]));
    assert.ok(line.every((p, i) => p.elapsed >= (line[i - 1]?.elapsed ?? 0)));
    assert.ok(Math.abs(line.at(-1)!.elapsed - measured[phase === "download" ? 0 : 1]) < 1e-9);
    assert.equal(line.at(-1)?.mbps, result[phase]);
  }
  assert.equal(pings.length, 0);
  assert.ok(measured.every(ms => ms >= 3000 && ms < 3300));
});

test("稳定延迟的波动为零, 高速链路自适应放大分块, 两路并发共享每方向 1 GiB 上限", async t => {
  let now = 0, active = 0, peak = 0;
  const totals = { GET: 0, POST: 0 };
  const sizes = new Set<number>();
  t.mock.method(performance, "now", () => now);
  t.mock.method(globalThis, "fetch", async (url: string, init: RequestInit) => {
    const n = size(url);
    if (!n) {
      now += 2;
      return empty();
    }
    totals[init.method as keyof typeof totals] += n;
    sizes.add(n);
    peak = Math.max(peak, ++active);
    await Promise.resolve();
    active--;
    now++;
    return init.method === "GET" ? stream(n) : empty();
  });
  const result = await run();
  assert.equal(result?.phase, "done");
  assert.equal(result.latency, 2);
  assert.equal(result.jitter, 0);
  assert.equal(peak, 2);
  assert.ok(sizes.has(block.length) && sizes.size > 1);
  assert.deepEqual(totals, { GET: 1024 ** 3, POST: 1024 ** 3 });
});

test("下载校验媒体类型和实际长度, 拒绝短包和超长数据", async t => {
  const api = t.mock.method(globalThis, "fetch");
  for (const reply of [(n: number) => stream(n - 1), (n: number) => stream(n + 1), () => Response.json({})]) {
    api.mock.mockImplementation((url: string) => size(url) ? reply(size(url)) : empty());
    await assert.rejects(run(), /测速.*异常/);
  }
});

test("并发测速遇到过期会话返回 null 并取消另一条请求", async t => {
  let now = 0, downloads = 0, stopped = false;
  t.mock.method(performance, "now", () => now);
  t.mock.method(globalThis, "fetch", async (url: string, init: RequestInit) => {
    const n = size(url);
    now++;
    if (!n) return empty();
    if (++downloads === 1) return stream(n);
    if (downloads === 2) return new Response(null, { status: 401 });
    return new Promise((_, reject) => init.signal!.addEventListener("abort", () => {
      stopped = true;
      reject(init.signal!.reason);
    }));
  });
  assert.equal(await run(), null);
  assert.equal(stopped, true);
});

test("启动前和请求中的取消保留中止原因, 超时显示中文信息", async t => {
  const controller = new AbortController();
  const api = t.mock.method(globalThis, "fetch", async (_: string, init: RequestInit) => {
    controller.abort();
    init.signal!.throwIfAborted();
  });
  await assert.rejects(runSpeedTest(AbortSignal.abort(), () => {}), { name: "AbortError" });
  assert.equal(api.mock.callCount(), 0);
  await assert.rejects(runSpeedTest(controller.signal, () => {}), { name: "AbortError" });
  assert.equal(api.mock.callCount(), 1);
  t.mock.method(AbortSignal, "timeout", (ms: number) => {
    assert.equal(ms, 25_000);
    return AbortSignal.abort();
  });
  await assert.rejects(run(), /测速超时/);
});

test("测速服务繁忙和网络中断使用本地提示", async t => {
  const api = t.mock.method(globalThis, "fetch", async () => new Response("internal detail", { status: 429 }));
  await assert.rejects(run(), /其他测速请求/);
  api.mock.mockImplementation(() => new Response("internal detail", { status: 503 }));
  await assert.rejects(run(), /暂时不可用/);
  api.mock.mockImplementation(() => { throw new Error("internal detail"); });
  await assert.rejects(run(), /检查与路由器的连接/);
});
