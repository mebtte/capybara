import { Button, Card } from "@heroui/react";
import type { Snapshot } from "../api/tasks";
import { Icon } from "../components/Icon";
import { limit, newRule, type Rule } from "./plans";
import { RuleRow } from "./RuleRow";
import { localTime, RouterTime } from "./Time";
import type { usePreview } from "./usePreview";

interface Props {
  rules: Rule[];
  patch: (rules: Rule[]) => void;
  snapshot: Snapshot;
  preview: ReturnType<typeof usePreview>;
}

export function PlanEditor({ rules, patch, snapshot, preview }: Props) {
  return (
    <Card className="task-plans">
      <Card.Header className="task-row">
        <Card.Title><Icon name="calendar" />运行计划</Card.Title>
        <Button size="sm" variant="secondary" isDisabled={rules.length >= limit} onPress={() => patch([...rules, newRule()])}>
          <Icon name="plus" />添加计划
        </Button>
      </Card.Header>
      {!rules.length && (
        <div className="task-empty">
          <strong className="font-medium text-foreground">仅手动运行</strong>
          <p>添加计划后, 路由器将按设定的时间运行任务.</p>
        </div>
      )}
      {rules.map((rule, i) => (
        <RuleRow key={i} index={i} rule={rule}
          edit={next => patch(rules.map((r, j) => j === i ? next : r))}
          remove={() => patch(rules.filter((_, j) => j !== i))} />
      ))}
      {rules.length >= limit && <p className="text-muted">已添加 {limit} 条计划</p>}
      {!!rules.length && (
        <div className="task-preview" aria-live="polite">
          <h3 className="flex items-center gap-2 font-medium"><Icon name="clock" />接下来 3 次运行</h3>
          {preview.error ? (
            <div className="task-row">
              <p role="alert" className="text-danger">{preview.error}</p>
              {preview.retry && <Button size="sm" variant="secondary" onPress={preview.retry}>重试</Button>}
            </div>
          ) : preview.loading ? "正在核对计划..." : preview.next.length ? (
            <div className="task-times">
              {preview.next.map(t => {
                const text = localTime(t, snapshot.timezone);
                return (
                  <time key={t} dateTime={new Date(t * 1000).toISOString()} title={text}>
                    <strong>{text.slice(11, 16)}</strong>{text.slice(0, 10)}{text.endsWith("UTC") && " UTC"}
                  </time>
                );
              })}
            </div>
          ) : <p>{rules.some(r => r.enabled) ? "当前时区暂无可用的运行时间" : "所有计划已关闭, 仅手动运行"}</p>}
        </div>
      )}
      <RouterTime time={snapshot.time} timezone={snapshot.timezone} />
    </Card>
  );
}
