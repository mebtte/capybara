import { useEffect, useState } from "react";
import { readJSON, request, responseError } from "../api/session";
import { mergeHistory, type StatusHistory } from "./history";

async function load(after: number, signal: AbortSignal) {
  const response = await request(`/api/session/status-history?after=${after}`, "GET", undefined, signal);
  if (response.status === 401) return null;
  if (!response.ok) throw responseError(response);
  const history = await readJSON<StatusHistory>(response, "session");
  if (!Number.isSafeInteger(history?.time) || !Array.isArray(history.points)) {
    throw responseError(response, "session", 0);
  }
  return history;
}

export function useStatusHistory(onSignOut: (session: null) => void) {
  const [history, setHistory] = useState<StatusHistory>();
  useEffect(() => {
    let current: StatusHistory | undefined;
    let pending: AbortController | undefined;
    async function update() {
      if (pending || document.hidden) return;
      const controller = new AbortController();
      pending = controller;
      try {
        const after = current?.points.at(-1)?.time ?? 0;
        const response = await load(after, AbortSignal.any([controller.signal, AbortSignal.timeout(8_000)]));
        if (controller.signal.aborted) return;
        if (!response) onSignOut(null);
        else {
          current = mergeHistory(current, response);
          setHistory(current);
        }
      } catch {
        // 实时状态和 WAN 日统计独立刷新. 暂时失败时保留已加载的历史.
      } finally {
        if (pending === controller) pending = undefined;
      }
    }
    const timer = setInterval(() => void update(), 60_000);
    const visibility = () => {
      if (!document.hidden) void update();
    };
    document.addEventListener("visibilitychange", visibility);
    void update();
    return () => {
      pending?.abort();
      clearInterval(timer);
      document.removeEventListener("visibilitychange", visibility);
    };
  }, [onSignOut]);
  return history;
}
