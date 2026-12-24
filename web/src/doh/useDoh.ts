import { useEffect, useRef, useState } from "react";
import { loadDoh, loadDohSetup, setupDoh, setupError, type DohCommand, type DohState } from "../api/doh";
import { message, SessionError } from "../api/session";

export type SessionChange = (session: null) => void;

// 编辑期间保留打开时的整组配置和版本, 只在主动提交或放弃更改后重新读取.
export function useDoh(onChange: SessionChange, paused = false, reset?: () => void) {
  const [saved, setSaved] = useState<DohState>();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [readError, setReadError] = useState("");
  const [attempt, setAttempt] = useState(0);
  const submitting = useRef(false);
  const watching = useRef(false);
  const pending = useRef<AbortController | undefined>(undefined);
  const retry = () => setAttempt(n => n + 1);

  function changed() {
    reset?.();
    setSaved(undefined);
    setError(message(new SessionError(412, "doh")));
  }

  useEffect(() => {
    let timer: ReturnType<typeof setTimeout>;
    function cancel() {
      clearTimeout(timer);
      pending.current?.abort();
    }
    async function refresh() {
      cancel();
      if (document.hidden || submitting.current || (paused && !watching.current)) return;
      const controller = new AbortController();
      pending.current = controller;
      const signal = AbortSignal.any([controller.signal, AbortSignal.timeout(15000)]);
      try {
        const task = await loadDohSetup(signal);
        if (controller.signal.aborted) return;
        if (!task) return onChange(null);
        if (task.state === "running") {
          watching.current = true;
          setReadError("");
          setBusy(true);
          timer = setTimeout(refresh, 1200);
          return;
        }
        if (watching.current) {
          watching.current = false;
          // 已取回任务结果, 清除断线期间的读取错误, 让保留的草稿可以重试.
          setReadError("");
          setBusy(false);
          if (task.state === "success") {
            reset?.();
            setError("");
            setSaved(undefined);
          } else if (task.state === "changed") changed();
          else {
            setError(setupError(task.reason, task.requestId));
            // 失败时保留草稿和原版本, 用户可以修正后重试.
            if (paused) return;
          }
        }
        const data = await loadDoh(signal);
        if (controller.signal.aborted) return;
        if (!data) return onChange(null);
        setSaved(data);
        setReadError("");
      } catch (cause) {
        if (controller.signal.aborted) return;
        setReadError(message(cause));
      }
      timer = setTimeout(refresh, watching.current ? 3000 : 15000);
    }
    void refresh();
    document.addEventListener("visibilitychange", refresh);
    return () => {
      cancel();
      document.removeEventListener("visibilitychange", refresh);
    };
  }, [onChange, paused, attempt]);

  async function send(command: DohCommand) {
    if (submitting.current || watching.current) return;
    submitting.current = true;
    pending.current?.abort();
    setBusy(true);
    setError("");
    setReadError("");
    try {
      const result = await setupDoh(command);
      if (!result) return onChange(null);
      // POST 只启动一次后台任务, 连接恢复时通过 GET 接续.
      watching.current = true;
    } catch (cause) {
      if (cause instanceof SessionError && cause.status === 412) changed();
      else setError(message(cause));
      setBusy(false);
    } finally {
      submitting.current = false;
      retry();
    }
  }
  return { saved, busy, send, error, readError, retry, clear: () => setError("") };
}
