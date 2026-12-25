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

// 概览图表, 拦截排行和规则命中次数共用同一时段和快照. 切到加密 DNS 时暂停轮询并保留时段.
export function useDnsReport(onChange: (session: null) => void, active: boolean) {
  const [period, setPeriod] = useState(defaultTrafficPeriodIndex);
  const range = `${periods[period].days}d` as const;
  const [report, setReport] = useState<DnsStats>();
  const [error, setError] = useState("");
  const [attempt, setAttempt] = useState(0);
  const reading = useRef<AbortController>(undefined);
  const retry = () => setAttempt(n => n + 1);

  useEffect(() => {
    if (!active) return;
    let timer: ReturnType<typeof setTimeout>;
    async function load() {
      clearTimeout(timer);
      reading.current?.abort();
      if (document.hidden) return;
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
  }, [range, attempt, onChange, active]);

  function select(next: number) {
    if (period === next) return;
    reading.current?.abort();
    setReport(undefined);
    setError("");
    setPeriod(next);
  }

  return { report, period, select, error, retry, ...summary(report?.points ?? []) };
}
