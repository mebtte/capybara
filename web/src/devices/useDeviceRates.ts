import { useEffect, useState } from "react";
import { loadDeviceRates } from "../api/deviceRates";
import type { DeviceScope } from "../api/devices";
import type { Bytes } from "../api/traffic";
import type { SessionExpired } from "./useDeviceList";

// 列表只轮询一个轻量接口. 弹窗打开或页面隐藏时取消在途请求, 恢复后重新获取.
export function useDeviceRates(active: boolean, onChange: SessionExpired, scope: DeviceScope) {
  const [rates, setRates] = useState<Map<string, Bytes> | null>();
  useEffect(() => {
    setRates(undefined);
    if (!active) return;
    let pending: AbortController | undefined;
    let timer: ReturnType<typeof setTimeout>;
    function pause() {
      clearTimeout(timer);
      pending?.abort();
    }
    async function poll() {
      pause();
      if (document.hidden) return;
      pending = new AbortController();
      const { signal } = pending;
      const start = performance.now();
      let delay = 2000;
      try {
        const next = await loadDeviceRates(AbortSignal.any([signal, AbortSignal.timeout(5000)]), scope);
        if (signal.aborted) return;
        if (!next) return onChange(null);
        setRates(next);
      } catch {
        if (signal.aborted) return;
        setRates(null);
        delay = 10000;
      }
      timer = setTimeout(poll, Math.max(500, delay - (performance.now() - start)));
    }
    void poll();
    document.addEventListener("visibilitychange", poll);
    return () => {
      pause();
      document.removeEventListener("visibilitychange", poll);
    };
  }, [active, onChange, scope]);
  return rates;
}
