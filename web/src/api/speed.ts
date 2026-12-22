import { logRequestId, withRequestId } from "./session.ts";

export interface SpeedProgress {
  phase: "latency" | "download" | "upload" | "done";
  progress: number;
  latency: number | null;
  jitter: number | null;
  download: number | null;
  upload: number | null;
}

type Direction = "download" | "upload";
// 方向内的计时单位为毫秒, 速率为截至采样时的平均带宽.
export interface BandwidthSample {
  direction: Direction;
  elapsed: number;
  mbps: number;
}

const binary = "application/octet-stream";
const probe = 32 * 1024;
const maxBlock = 16 * 1024 * 1024;
const maxBytes = 1024 * 1024 * 1024;
export const bandwidthDuration = 3000;
const expired = Symbol("expired");
class SpeedError extends Error {
  constructor(text: string, response?: Response) {
    super(withRequestId(text, logRequestId(response)));
  }
}

async function transfer(signal: AbortSignal, bytes: number, upload?: Uint8Array<ArrayBuffer>) {
  signal.throwIfAborted();
  const headers = new Headers({ "X-Capybara-Request": "1" });
  if (upload) headers.set("Content-Type", binary);
  const response = await fetch(`/api/session/speed?bytes=${bytes}`, {
    method: upload ? "POST" : "GET", body: upload, headers, signal,
    mode: "same-origin", referrerPolicy: "same-origin", cache: "no-store", redirect: "error",
  });
  signal.throwIfAborted();
  if (response.status === 401) throw expired;
  if (response.status === 429) throw new SpeedError("路由器正在处理其他测速请求, 请稍后重试", response);
  if (response.status !== (bytes && !upload ? 200 : 204)) throw new SpeedError("路由器测速服务暂时不可用", response);
  if (!bytes || upload) return;

  // 逐块消费响应并核对实际字节数, 只把完整的传输计入带宽.
  const type = response.headers.get("Content-Type")?.split(";")[0].trim().toLowerCase();
  if (type !== binary || !response.body) throw new SpeedError("测速响应格式异常, 请重试", response);
  const reader = response.body.getReader();
  let received = 0;
  try {
    while (received <= bytes) {
      const { done, value } = await reader.read();
      signal.throwIfAborted();
      if (done) break;
      received += value.byteLength;
    }
  } finally {
    reader.releaseLock();
  }
  if (received !== bytes) throw new SpeedError("测速数据长度异常, 请重试", response);
}

// 每次请求目标约为 180 ms, 按 2 的幂次调整大小, 兼顾低速链路和千兆局域网.
function blockSize(bytes: number, ms: number) {
  const estimate = bytes * 180 / Math.max(ms, 1);
  return Math.min(maxBlock, Math.max(4096, 2 ** Math.round(Math.log2(estimate))));
}

async function bandwidth(signal: AbortSignal, direction: Direction, update: (fraction: number, sample: BandwidthSample) => void) {
  // 上传共用只读缓冲区, 每轮按实际大小创建视图.
  const buffer = direction === "upload" ? new Uint8Array(maxBlock) : undefined;
  const send = (n: number) => transfer(signal, n, buffer?.subarray(0, n));
  const warmup = performance.now();
  await send(probe);
  const start = performance.now();
  const initial = Math.min(1024 * 1024, blockSize(probe, start - warmup));
  let remaining = maxBytes - probe;
  let completed = 0;
  let reported = start;

  function publish(fraction: number, elapsed: number) {
    update(fraction, { direction, elapsed, mbps: completed * 8 / (elapsed * 1000) });
  }

  async function worker() {
    let size = initial;
    while (remaining > 0 && performance.now() - start < bandwidthDuration) {
      // 两路请求共享总量上限, 先预留传输额度, 成功后按同一段实际耗时计算合计速率.
      const n = Math.min(size, remaining);
      remaining -= n;
      const began = performance.now();
      await send(n);
      const now = performance.now();
      completed += n;
      if (now - reported >= 100) {
        const elapsed = now - start;
        const fraction = Math.max(elapsed / bandwidthDuration, completed / (maxBytes - probe));
        publish(Math.min(0.98, fraction), elapsed);
        reported = now;
      }
      size = blockSize(n, now - began);
    }
  }
  if (initial >= 256 * 1024) await Promise.all([worker(), worker()]);
  else await worker();
  const elapsed = performance.now() - start;
  if (!completed || elapsed <= 0) throw new SpeedError("测速用时异常, 请重试");
  publish(1, elapsed);
}

export async function runSpeedTest(
  signal: AbortSignal,
  onProgress: (progress: SpeedProgress, sample?: BandwidthSample) => void,
): Promise<SpeedProgress | null> {
  const cancel = new AbortController();
  const timeout = AbortSignal.timeout(25_000);
  const task = AbortSignal.any([signal, timeout, cancel.signal]);
  const result: SpeedProgress = {
    phase: "latency", progress: 0, latency: null, jitter: null, download: null, upload: null,
  };
  function report(phase: SpeedProgress["phase"], progress: number, sample?: BandwidthSample) {
    task.throwIfAborted();
    result.phase = phase;
    result.progress = progress;
    onProgress({ ...result }, sample);
  }
  try {
    report("latency", 0);
    // 首次请求预热连接, 取后续 7 次 HTTP 往返时间的中位数.
    await transfer(task, 0);
    const samples: number[] = [];
    let totalDelta = 0;
    for (let i = 1; i <= 7; i++) {
      const start = performance.now();
      await transfer(task, 0);
      samples.push(performance.now() - start);
      // 波动按采样顺序取相邻 RTT 绝对差的均值, 中位数使用排序后的副本.
      if (i > 1) {
        totalDelta += Math.abs(samples[i - 1] - samples[i - 2]);
        result.jitter = totalDelta / (i - 1);
      }
      const sorted = [...samples].sort((a, b) => a - b);
      result.latency = (sorted[Math.floor((i - 1) / 2)] + sorted[Math.floor(i / 2)]) / 2;
      report("latency", 0.1 * i / 7);
    }
    for (const direction of ["download", "upload"] as const) {
      const base = direction === "download" ? 0.1 : 0.55;
      report(direction, base);
      await bandwidth(task, direction, (fraction, sample) => {
        // 曲线使用本方向预热后的实际计时. 进度还受传输总量影响, 单独上报.
        result[direction] = sample.mbps;
        report(direction, base + fraction * 0.45, sample);
      });
    }
    report("done", 1);
    return result;
  } catch (cause) {
    signal.throwIfAborted();
    if (cause === expired) return null;
    if (timeout.aborted) throw new SpeedError("测速超时, 请检查与路由器的连接");
    if (cause instanceof SpeedError) throw cause;
    throw new SpeedError("测速中断, 请检查与路由器的连接后重试");
  } finally {
    // 任一路失败或会话过期时, 立即取消仍在传输的请求.
    cancel.abort();
  }
}
