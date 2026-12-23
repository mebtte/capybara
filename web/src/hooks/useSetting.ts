import { useCallback, useEffect, useState } from "react";
import { message } from "../api/session";

// 设置页共享读取和会话过期处理. 切换菜单时取消该页面的读取.
export function useSetting<T>(load: (signal: AbortSignal) => Promise<T | null>, onChange: (session: null) => void,
  refreshMs: number | null = 0, timeoutMs = 15_000) {
  const [saved, setSaved] = useState<T>();
  const [error, setError] = useState("");
  const [attempt, setAttempt] = useState(0);

  // 需要动态数据的页面可指定刷新间隔. 暂停时取消在途请求, 防止旧数据覆盖弹窗保存的结果.
  useEffect(() => {
    if (refreshMs === null) return;
    const controller = new AbortController();
    let timer: ReturnType<typeof setTimeout>;
    async function refresh() {
      const signal = AbortSignal.any([controller.signal, AbortSignal.timeout(timeoutMs)]);
      try {
        const result = await load(signal);
        if (controller.signal.aborted) return;
        if (result === null) return onChange(null);
        setSaved(result);
        setError("");
      } catch (cause) {
        if (controller.signal.aborted) return;
        setError(message(cause));
      }
      if (refreshMs) timer = setTimeout(refresh, refreshMs);
    }
    setError("");
    void refresh();
    return () => { clearTimeout(timer); controller.abort(); };
  }, [load, attempt, onChange, refreshMs, timeoutMs]);

  function apply(result: T | null) {
    if (result === null) onChange(null);
    else setSaved(result);
  }

  // 保存结果待确认时丢弃旧快照, 重新加载成功后再允许编辑.
  function invalidate(cause: unknown) {
    setSaved(undefined);
    setError(message(cause));
  }

  const retry = useCallback(() => setAttempt(n => n + 1), []);
  return { saved, apply, invalidate, error, clear: () => setSaved(undefined), retry };
}
