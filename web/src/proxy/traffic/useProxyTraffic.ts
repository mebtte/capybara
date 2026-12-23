import { useEffect, useState } from "react";
import { loadProxyTraffic, type ProxyTraffic } from "../../api/proxyTraffic";
import { message } from "../../api/session";
import type { SessionChange } from "../useProxy";
import { trafficParams, type Selection } from "./selection";

export function useProxyTraffic(selection: Partial<Selection>, onChange: SessionChange) {
  const { source, subscription, date } = selection;
  const query = trafficParams(selection);
  const [result, setResult] = useState<{ scope: string; query: string; data: ProxyTraffic }>();
  const [error, setError] = useState("");
  const [attempt, setAttempt] = useState(0);
  const scope = trafficParams({ source, subscription });

  useEffect(() => {
    let timer: ReturnType<typeof setTimeout>;
    let current: AbortController | undefined;
    function cancel() {
      clearTimeout(timer);
      current?.abort();
    }
    async function refresh() {
      const request = current = new AbortController();
      try {
        const data = await loadProxyTraffic(query, AbortSignal.any([request.signal, AbortSignal.timeout(15_000)]));
        if (request.signal.aborted) return;
        if (!data) return onChange(null);
        setResult({ scope, query, data });
        setError("");
      } catch (cause) {
        if (request.signal.aborted) return;
        setError(message(cause));
      }
      timer = setTimeout(refresh, 15_000);
    }
    function start() {
      cancel();
      if (!document.hidden) {
        // 拖动图表时直接用本地日值更新汇总, 停下后再查询该日的排行.
        if (date) timer = setTimeout(refresh, 120);
        else void refresh();
      }
    }
    setError("");
    start();
    document.addEventListener("visibilitychange", start);
    return () => { cancel(); document.removeEventListener("visibilitychange", start); };
  }, [scope, query, date, attempt, onChange]);

  // 同一筛选下的历史覆盖所有时间范围, 排名则与本次查询一一对应.
  const data = result?.scope === scope ? result.data : undefined;
  return { data, ready: result?.query === query, error, retry: () => setAttempt(n => n + 1) };
}
