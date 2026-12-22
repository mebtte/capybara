import { Button, Card, Spinner } from "@heroui/react";
import { Fragment, useCallback, useState } from "react";
import { taskRequest, type Run } from "../api/tasks";
import { CopyButton } from "../components/CopyButton";
import { Icon } from "../components/Icon";
import { useSetting } from "../hooks/useSetting";
import { RunStatus } from "./RunStatus";
import { localTime } from "./Time";

type OnChange = (session: null) => void;

function Output({ run, onChange }: { run: Run; onChange: OnChange }) {
  const read = useCallback((signal: AbortSignal) => taskRequest("output", { id: run.taskId, runId: run.id }, signal),
    [run.taskId, run.id]);
  const { saved, error, retry } = useSetting(read, onChange);
  return (
    <div className="task-output">
      <div className="task-row">
        <span>退出码 {run.exitCode ?? "-"}</span>
        {saved?.output && <CopyButton text={saved.output} label="复制输出" />}
      </div>
      {error ? (
        <div className="task-row">
          <p className="text-danger" role="alert">{error}</p>
          <Button size="sm" variant="secondary" onPress={retry}>重试</Button>
        </div>
      )
        : saved ? <pre>{saved.output || "暂无输出"}</pre> : <Spinner size="sm" />}
    </div>
  );
}

interface Props {
  id: string;
  timezone: string;
  sequence: string;
  onChange: OnChange;
}

export function History({ id, timezone, sequence, onChange }: Props) {
  const [expanded, setExpanded] = useState<number>();
  // 列表中有新记录或运行状态变化时刷新, 详情展开时才读取对应输出.
  const read = useCallback((signal: AbortSignal) => taskRequest("history", { id }, signal), [id, sequence]);
  const { saved: runs, error, retry } = useSetting(read, onChange);
  return (
    <Card>
      <Card.Header className="task-row">
        <Card.Title><Icon name="clock" />最近运行</Card.Title>
        <p className="text-sm text-muted">{id ? "保留最近 100 条" : "显示最近 30 条"}</p>
      </Card.Header>
      {error && (
        <div className="task-row">
          <p role="alert" className="text-danger">{error}</p>
          <Button size="sm" variant="secondary" onPress={retry}>重新加载</Button>
        </div>
      )}
      {!runs && !error && <Spinner className="mx-auto" />}
      {runs?.length === 0 && <p className="task-empty">暂无运行记录</p>}
      {!!runs?.length && (
        <div className="task-history">
          <table className="task-table" aria-label="最近运行">
            <thead><tr>
              {!id && <th>任务名称</th>}<th>开始时间</th><th>触发方式</th><th>耗时</th><th>结果</th><th>输出</th>
            </tr></thead>
            <tbody>{runs.map(run => {
              const open = expanded === run.id;
              return (
                <Fragment key={run.id}>
                  <tr>
                    {!id && <td data-label="任务名称">{run.name}</td>}
                    <td data-label="开始时间">{localTime(run.startedAt, timezone)}</td>
                    <td data-label="触发方式">{run.trigger === "manual" ? "手动" : "定时"}</td>
                    <td data-label="耗时">{run.durationMs == null ? "-" : run.durationMs / 1000 + " 秒"}</td>
                    <td data-label="结果"><RunStatus run={run} /></td>
                    <td data-label="输出">
                      <Button size="sm" variant="ghost" isDisabled={run.status === "running"} aria-expanded={open}
                        onPress={() => setExpanded(open ? undefined : run.id)}>
                        {open ? "收起" : "查看"}
                      </Button>
                    </td>
                  </tr>
                  {open && (
                    <tr className="task-detail">
                      <td colSpan={id ? 5 : 6}><Output run={run} onChange={onChange} /></td>
                    </tr>
                  )}
                </Fragment>
              );
            })}</tbody>
          </table>
        </div>
      )}
    </Card>
  );
}
