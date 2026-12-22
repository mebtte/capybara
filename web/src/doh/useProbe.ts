import { useEffect, useState } from "react";
import { testDoh, type DohResult, type DohTest } from "../api/doh";
import { message } from "../api/session";
import type { SessionChange } from "./useDoh";

// 弹窗和列表共用显式测试, 仅保留本次输入对应的结果.
export function useProbe(onChange: SessionChange) {
  const [busy, setBusy] = useState(false);
  const [results, setResults] = useState<DohResult[]>();
  const [error, setError] = useState("");
  const [controller] = useState(() => new AbortController());
  useEffect(() => () => controller.abort(), [controller]);

  function clear() {
    setResults(undefined);
    setError("");
  }

  async function test(request: DohTest) {
    if (busy) return;
    setBusy(true);
    clear();
    try {
      const rows = await testDoh(request, AbortSignal.any([controller.signal, AbortSignal.timeout(15000)]));
      if (!rows) return onChange(null);
      setResults(rows);
    } catch (cause) {
      if (!controller.signal.aborted) setError(message(cause));
    } finally {
      setBusy(false);
    }
  }
  return { busy, results, error, test, clear };
}
