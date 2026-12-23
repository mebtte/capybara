import { useCallback, useEffect, useRef, useState } from "react";
import type { DeviceScope } from "../api/devices";
import { message, SessionError } from "../api/session";
import { loadTraffic, trafficRetryDelay, transferRate, type Bytes, type DeviceTraffic } from "../api/traffic";
import type { SessionExpired } from "./useDeviceList";

export function useTraffic(mac: string, onChange: SessionExpired, paused: boolean, online: boolean, scope: DeviceScope) {
  const [data, setData] = useState<DeviceTraffic>();
  const [rates, setRates] = useState<Record<DeviceScope, Bytes | null> | null>(null);
  const [failure, setFailure] = useState<{ status: number; text: string }>();
  const [attempt, setAttempt] = useState(0);
  // 归档修复只影响计划状态. 立即刷新时沿用现有统计和速率采样基线.
  const refreshNow = useRef<(() => void) | null>(null);
  const refresh = useCallback(() => refreshNow.current?.(), []);
  // 查询和重置都可能发现运行配置不一致. 修复完成后从新的采样开始计算速率.
  const suspended = paused || failure?.status === 412;
  const reportFailure = useCallback((cause: unknown) => {
    const status = cause instanceof SessionError ? cause.status : 0;
    setData(undefined);
    setRates(null);
    setFailure({ status, text: message(cause) });
    return status;
  }, []);
  const retry = useCallback(() => {
    setData(undefined);
    setRates(null);
    setFailure(undefined);
    setAttempt(n => n + 1);
  }, []);

  useEffect(() => {
    // 确认重置期间中断在途的查询. 关闭弹窗后为当前设备重新采样.
    if (suspended) return;
    let pending: AbortController | undefined;
    let timer: ReturnType<typeof setTimeout>;
    let failures = 0;
    let previous: { data: DeviceTraffic; time: number } | undefined;

    async function update() {
      pending = new AbortController();
      const { signal } = pending;
      const start = performance.now();
      try {
        const result = await loadTraffic(mac, AbortSignal.any([signal, AbortSignal.timeout(12_000)]));
        if (signal.aborted) return;
        if (!result) return onChange(null);
        const now = performance.now();
        // 三种速率共用同一对采样, 切换分类时可直接展示同口径的差值.
        setRates(online && previous ? {
          traffic: transferRate(previous.data, result, now - previous.time),
          trafficInternet: transferRate(previous.data, result, now - previous.time, "trafficInternet"),
          trafficLAN: transferRate(previous.data, result, now - previous.time, "trafficLAN"),
        } : null);
        previous = { data: result, time: now };
        setData(result);
        setFailure(undefined);
        failures = 0;
        // 在线速率和历史加载跟随 nlbwmon 刷新间隔. 离线汇总读取完成后按低频更新.
        const interval = online || result.states.includes("loading") ? 2000 : 30_000;
        timer = setTimeout(update, Math.max(500, interval - (now - start)));
      } catch (cause) {
        if (signal.aborted) return;
        const status = reportFailure(cause);
        // 实时采样中断后重建速率基线. 历史归档的状态始终随成功的实时采样刷新.
        previous = undefined;
        const delay = trafficRetryDelay(status, failures++);
        if (delay !== null) timer = setTimeout(update, delay);
      }
    }
    function cancel() {
      pending?.abort();
      clearTimeout(timer);
    }
    function refreshSample() {
      cancel();
      if (!document.hidden) void update();
    }
    function resume() {
      previous = undefined;
      refreshSample();
    }
    setFailure(undefined);
    setRates(null);
    refreshNow.current = refreshSample;
    resume();
    document.addEventListener("visibilitychange", resume);
    return () => {
      refreshNow.current = null;
      cancel();
      document.removeEventListener("visibilitychange", resume);
    };
  }, [mac, attempt, onChange, suspended, reportFailure, online]);

  return { data, rate: rates?.[scope], failure, retry, refresh, reportFailure };
}
