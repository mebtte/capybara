import { Alert, Button } from "@heroui/react";
import { useCallback } from "react";
import { taskRequest, type Summary } from "../api/tasks";
import { useSetting } from "../hooks/useSetting";
import { edit, type Draft } from "./draft";
import { describe } from "./plans";

export interface ConflictProps {
  draft: Draft;
  latest?: Summary;
  timezone: string;
  change: (draft: Draft) => void;
  onChange: (session: null) => void;
}

export function Conflict({ draft, latest, timezone, change, onChange }: ConflictProps) {
  const id = latest?.id;
  const read = useCallback((signal: AbortSignal) => id
    ? taskRequest("detail", { id }, signal) : Promise.resolve(undefined), [id]);
  const { saved, error, retry } = useSetting(read, onChange);
  const removed = draft.base && !latest;
  // 重载详情后才允许保留草稿并重新确认, 新的保存请求携带本次核对的版本.
  const ready = !latest || (saved && saved.id === latest.id && saved.revision === latest.revision && saved.timezone === timezone);
  const refreshed = edit(timezone, saved ?? draft.fields.action);
  return (
    <Alert status="warning" className="task-conflict">
      <Alert.Indicator />
      <Alert.Content className="gap-2">
        <Alert.Title>{removed ? "任务已删除" : "任务或系统时区已变化"}</Alert.Title>
        <Alert.Description>当前时区 {timezone}. {removed ? "可将草稿另存为新任务." : "请核对最新设置, 再确认保存草稿."}</Alert.Description>
        {latest && (
          <details>
            <summary className="cursor-pointer">
              当前任务 {latest.name} · {latest.action ? "重启路由器" : latest.timeout + " 分钟"}
            </summary>
            {latest.plans.map((p, i) => <p key={i}>{p.enabled ? "已启用" : "已停用"} · {describe(p)}</p>)}
            {saved && !saved.action && <pre>{saved.code}</pre>}
          </details>
        )}
        {error && <p role="alert" className="text-danger">{error}</p>}
        <div className="flex flex-wrap gap-2">
          {!ready ? <Button size="sm" variant="secondary" onPress={retry}>重新核对</Button> : (
            <>
              {latest && <Button size="sm" variant="secondary" onPress={() => change(refreshed)}>加载最新值</Button>}
              <Button size="sm" onPress={() => change({ ...refreshed, fields: draft.fields })}>
                {removed ? "另存为新任务" : "保留草稿"}
              </Button>
            </>
          )}
        </div>
      </Alert.Content>
    </Alert>
  );
}
