import { useCallback, useEffect, useRef, useState } from "react";
import { changeProxy, loadProxy, type ProxyChange, type ProxyState } from "../api/proxy";
import { message, SessionError } from "../api/session";

export type SessionChange = (session: null) => void;

const preparation: Partial<Record<ProxyChange["action"], string>> = {
  "refresh-rules": "正在更新域名和 IP 规则库",
  install: "正在准备安装 Mihomo",
  "check-update": "正在检查 Mihomo 更新",
  update: "正在准备更新 Mihomo",
};

export interface ProxyPanel {
  state: ProxyState;
  onChange: SessionChange;
  busy: boolean;
  error: string;
  save: (command: ProxyChange) => Promise<boolean>;
  clearError: () => void;
  reload: () => void;
}

// 设置页传 0, 只在进入页面, 切回前台, 保存或任务进行时读取.
export function useProxy(onChange: SessionChange, interval: number) {
  const [state, setState] = useState<ProxyState>();
  const [sending, setSending] = useState<ProxyChange["action"]>();
  const [error, setError] = useState("");
  const [readError, setReadError] = useState("");
  const [attempt, setAttempt] = useState(0);
  const submitted = useRef(false);
  const pending = useRef<AbortController | undefined>(undefined);
  const busy = !!sending || state?.task.state === "running";

  useEffect(() => {
    let timer: ReturnType<typeof setTimeout>;
    function cancel() {
      clearTimeout(timer);
      pending.current?.abort();
    }
    async function refresh() {
      cancel();
      if (document.hidden || submitted.current) return;
      const controller = new AbortController();
      pending.current = controller;
      let delay = interval;
      try {
        const result = await loadProxy(AbortSignal.any([controller.signal, AbortSignal.timeout(15_000)]));
        if (controller.signal.aborted) return;
        if (!result) return onChange(null);
        setState(result);
        setReadError("");
        if (result.task.state === "running") delay = interval ? 1200 : 5000;
      } catch (cause) {
        if (controller.signal.aborted) return;
        setReadError(message(cause));
        delay = interval ? 5000 : 0;
      }
      if (delay) timer = setTimeout(refresh, delay);
    }
    void refresh();
    document.addEventListener("visibilitychange", refresh);
    return () => {
      cancel();
      document.removeEventListener("visibilitychange", refresh);
    };
  }, [attempt, interval, onChange]);

  const retry = useCallback(() => setAttempt(n => n + 1), []);
  const reset = useCallback(() => {
    setState(undefined);
    setReadError("");
    setError("");
    retry();
  }, [retry]);
  async function save(command: ProxyChange) {
    if (submitted.current || busy) return false;
    // 中止先前的读取, 防止旧请求迟到覆盖刚保存的状态.
    pending.current?.abort();
    submitted.current = true;
    setSending(command.action);
    setError("");
    try {
      const result = await changeProxy(command);
      if (result) setState(result);
      else onChange(null);
      return true;
    } catch (cause) {
      setError(message(cause));
      // 遇到版本冲突时关闭旧弹窗, 重读资源供用户核对后再次确认.
      if (cause instanceof SessionError && cause.status === 412) {
        setState(undefined);
        return true;
      }
      return false;
    } finally {
      submitted.current = false;
      setSending(undefined);
      retry();
    }
  }
  // 请求受理前先显示准备阶段. 保留上次读到的状态, 请求失败后仍可重试.
  const progress = sending && preparation[sending];
  const view: ProxyState | undefined = state && progress
    ? { ...state, task: { state: "running", action: sending, progress } }
    : state;
  const panel = view && { state: view, onChange, busy, save, error, clearError: () => setError(""), reload: retry };
  return { panel, error: readError || error, retry, reset };
}
