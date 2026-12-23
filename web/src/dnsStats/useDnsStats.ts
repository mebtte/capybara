import { createContext, useContext, useEffect, useRef, useState } from "react";
import { dnsStats, type DnsStats, type Period } from "../api/dnsStats";
import { message } from "../api/session";
import { summary } from "./metrics";

type Status = ReturnType<typeof useDnsReport>;
export const StatsContext = createContext<Status | null>(null);

export function useDnsStats() {
  return useContext(StatsContext)!;
}

// 两张卡片共享同一时段和快照. 新的选择和写入会取消旧的读取, 控制面板退出后停止轮询.
export function useDnsReport(onChange: (session: null) => void) {
  const [period, setPeriod] = useState<Period>("24h");
  const [report, setReport] = useState<DnsStats>();
  const [error, setError] = useState("");
  const [saveError, setSaveError] = useState("");
  const [busy, setBusy] = useState(false);
  const [attempt, setAttempt] = useState(0);
  const reading = useRef<AbortController>(undefined);
  const saving = useRef<AbortController>(undefined);
  const retry = () => setAttempt(n => n + 1);

  useEffect(() => () => saving.current?.abort(), []);
  useEffect(() => {
    if (busy) return;
    let timer: ReturnType<typeof setTimeout>;
    async function load() {
      clearTimeout(timer);
      reading.current?.abort();
      if (document.hidden || saving.current) return;
      const c = new AbortController();
      reading.current = c;
      try {
        const data = await dnsStats(period, AbortSignal.any([c.signal, AbortSignal.timeout(15000)]));
        if (c.signal.aborted) return;
        if (!data) return onChange(null);
        setReport(data);
        setError("");
      } catch (cause) {
        if (c.signal.aborted) return;
        setError(message(cause));
      }
      timer = setTimeout(load, 30000);
    }
    void load();
    document.addEventListener("visibilitychange", load);
    return () => {
      clearTimeout(timer);
      reading.current?.abort();
      document.removeEventListener("visibilitychange", load);
    };
  }, [period, attempt, onChange, busy]);

  function select(next: Period) {
    if (saving.current || period === next) return;
    reading.current?.abort();
    setReport(undefined);
    setError("");
    setPeriod(next);
  }

  async function configure(enhanced: boolean) {
    if (!report || saving.current || error) return;
    reading.current?.abort();
    const c = new AbortController();
    saving.current = c;
    setSaveError("");
    setBusy(true);
    try {
      const result = await dnsStats(period, AbortSignal.any([c.signal, AbortSignal.timeout(30000)]), { enhanced, revision: report.revision });
      if (c.signal.aborted) return;
      if (!result) return onChange(null);
      setReport(result);
    } catch (cause) {
      // 写入失败后重新读取当前状态, 包括另一端已修改设置的情况.
      if (!c.signal.aborted) {
        setSaveError(message(cause));
        setReport(undefined);
      }
    } finally {
      saving.current = undefined;
      setBusy(false);
    }
  }

  return { report, period, select, error, retry, busy, configure, saveError, ...summary(report?.points ?? []) };
}
