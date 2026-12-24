import { useEffect, useRef, useState } from "react";
import { message, SessionError } from "../api/session";
import { changeSync, loadSync, type SyncStatus, type SyncCommand, type SyncResource } from "../api/webdav";

export interface SyncProps {
  resource: SyncResource;
  revision: string;
  busy: boolean;
  onChange: (session: null) => void;
  // 双向同步完成后刷新本机列表. 单向备份只刷新备份状态.
  reload?: () => void;
}

export function useSync({ resource, revision, busy, onChange, reload }: SyncProps) {
  const [status, setStatus] = useState<SyncStatus>();
  const [sending, setSending] = useState<SyncCommand["action"]>();
  const [error, setError] = useState("");
  const [loadError, setLoadError] = useState("");
  const [attempt, setAttempt] = useState(0);
  const pending = useRef<AbortController | undefined>(undefined);
  const previous = useRef<SyncStatus | undefined>(undefined);
  const posting = useRef(false);

  // 本地保存后立即读状态. 页面可见时跟踪后台任务, 同步完成后重载对应的记录列表.
  useEffect(() => {
    if (busy || sending) return;
    let timer: ReturnType<typeof setTimeout>;
    const controller = new AbortController();
    pending.current = controller;
    async function refresh() {
      if (document.hidden || controller.signal.aborted) return;
      let delay = 5000;
      try {
        const next = await loadSync(resource, AbortSignal.any([controller.signal, AbortSignal.timeout(10_000)]));
        if (controller.signal.aborted) return;
        if (!next) return onChange(null);
        const prior = previous.current;
        previous.current = next;
        setStatus(next);
        setLoadError("");
        if (prior && !next.running && (prior.running || prior.lastAt !== next.lastAt)) reload?.();
        delay = next.running ? 1200 : 30000;
      } catch (cause) {
        if (controller.signal.aborted) return;
        setLoadError(message(cause));
      }
      timer = setTimeout(refresh, delay);
    }
    function visible() {
      if (!document.hidden) setAttempt(n => n + 1);
    }
    document.addEventListener("visibilitychange", visible);
    void refresh();
    return () => {
      controller.abort();
      clearTimeout(timer);
      document.removeEventListener("visibilitychange", visible);
    };
  }, [resource, revision, busy, sending, attempt, onChange, reload]);

  const locked = busy || !!sending || !!status?.running || !!loadError;
  async function submit(action: SyncCommand["action"], snapshot: SyncStatus,
    choices: SyncCommand["choices"] = {}, plan?: SyncCommand["plan"]) {
    if (posting.current || locked) return false;
    posting.current = true;
    pending.current?.abort();
    setSending(action);
    setError("");
    try {
      const next = await changeSync(resource, { action, revision: snapshot.revision, choices, plan });
      if (!next) onChange(null);
      else {
        previous.current = next;
        setStatus(next);
        if (!next.running && action !== "disable" && action !== "schedule") reload?.();
      }
      return true;
    } catch (cause) {
      setError(message(cause));
      if (cause instanceof SessionError && cause.status === 412) {
        setStatus(undefined);
        reload?.();
        return true;
      }
      return false;
    } finally {
      posting.current = false;
      setSending(undefined);
    }
  }
  return {
    resource, label: resource === "tasks" ? "备份" : "同步", onChange,
    status, locked, sending, error, loadError, submit,
    // 计划冲突只阻止修改计划. 手动执行独立于 cron, 恢复中的任务等结果确认后再操作.
    manualLocked: locked || status?.cron === "pending",
    waiting: status?.cron === "pending" || status?.cron === "conflict",
    clearError: () => setError(""), retry: () => setAttempt(n => n + 1),
  };
}

export type Sync = ReturnType<typeof useSync>;
