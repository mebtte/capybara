import { createContext, useContext, useEffect, useRef, useState } from "react";
import { dnsStats, type DnsStats } from "../api/dnsStats";
import { defaultTrafficPeriodIndex, periods } from "../api/trafficPeriods";
import { message } from "../api/session";
import { summary } from "./metrics";

type Status = ReturnType<typeof useDnsReport>;
export const StatsContext = createContext<Status | null>(null);

export function useDnsStats() {
  return useContext(StatsContext)!;
}

// 概览图表和规则命中次数共用同一时段和快照. 切到加密 DNS 时暂停轮询并保留时段.
export function useDnsReport(onChange: (session: null) => void, active: boolean) {
  const [period, setPeriod] = useState(defaultTrafficPeriodIndex);
  const range = `${periods[period].days}d` as const;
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
    if (!active || busy) return;
    let timer: ReturnType<typeof setTimeout>;
    async function load() {
      clearTimeout(timer);
      reading.current?.abort();
      if (document.hidden || saving.current) return;
      const c = new AbortController();
      reading.current = c;
      try {
        const data = await dnsStats(range, AbortSignal.any([c.signal, AbortSignal.timeout(15000)]));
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
  }, [range, attempt, onChange, busy, active]);

  function select(next: number) {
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
      const result = await dnsStats(range, AbortSignal.any([c.signal, AbortSignal.timeout(30000)]), { enhanced, revision: report.revision });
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
