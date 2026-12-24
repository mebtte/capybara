import { useEffect, useState } from "react";
import { message, SessionError } from "../api/session";
import { PlanError, taskRequest, type Preview } from "../api/tasks";
import { encode, ruleProblem, type Rule } from "./plans";

export function usePreview(rules: Rule[], snapshot: { time: number; timezone?: string }, onChange: (session: null) => void) {
  const [attempt, setAttempt] = useState(0);
  const [result, setResult] = useState<{ rules: Rule[]; data?: Preview; error?: string }>();
  const invalid = ruleProblem(rules);
  const minute = Math.floor(snapshot.time / 60);
  useEffect(() => {
    if (!rules.length || invalid) return;
    const controller = new AbortController();
    const timer = setTimeout(async () => {
      try {
        const signal = AbortSignal.any([controller.signal, AbortSignal.timeout(15000)]);
        const data = await taskRequest("preview", { plans: rules.map(encode) }, signal);
        if (controller.signal.aborted) return;
        if (!data) return onChange(null);
        setResult({ rules, data });
      } catch (cause) {
        if (controller.signal.aborted) return;
        const error = cause instanceof PlanError ? cause.message
          : cause instanceof SessionError && cause.status === 400
            ? "请核对 Cron 表达式的字段范围, 步长和日期组合" : message(cause);
        setResult({ rules, error });
      }
    }, 250);
    return () => { clearTimeout(timer); controller.abort(); };
  }, [rules, invalid, minute, snapshot.timezone, attempt, onChange]);

  // 输入变化后立即使上次预览失效, 避免把未经校验的计划提交给路由器.
  const current = result?.rules === rules ? result : undefined;
  const data = current?.data;
  const changed = data && snapshot.timezone && data.timezone !== snapshot.timezone;
  const error = invalid || current?.error || (changed ? "系统时区已变化, 请刷新任务" : "");
  return {
    next: data?.next ?? [], timezone: data?.timezone, error, loading: !!rules.length && !data && !error,
    retry: current?.error ? () => { setResult(undefined); setAttempt(n => n + 1); } : undefined,
  };
}
