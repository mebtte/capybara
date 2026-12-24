import { Button, Card, Spinner } from "@heroui/react";
import { Fragment, useCallback, useState } from "react";
import { taskRequest, type Run, type Summary } from "../api/tasks";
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

export function historySequence(task: Summary) {
  return [task.id, task.last?.id, task.last?.status, task.next[0]].join();
}

export function History(props: Props) {
  return (
    <Card>
      <Card.Header className="task-row">
        <Card.Title><Icon name="clock" />最近运行</Card.Title>
        <p className="text-sm text-muted">{!props.id && "显示最近 30 条 · "}保留 90 天</p>
      </Card.Header>
      <RunHistory {...props} />
    </Card>
  );
}

const pageSize = 30;

export function RunHistory({ id, timezone, sequence, onChange }: Props) {
  const [expanded, setExpanded] = useState<number>();
  const [cursors, setCursors] = useState<number[]>([]);
  const before = cursors.at(-1);
  // 单任务多取一条判断是否还有下一页. 轮询刷新时保留当前页, 展开后才读取单次输出.
  const read = useCallback((signal: AbortSignal) =>
    taskRequest("history", id ? { id, before, limit: pageSize + 1 } : { id }, signal), [id, before, sequence]);
  const { saved, error, retry, clear } = useSetting(read, onChange);
  const runs = saved?.slice(0, pageSize);
  const next = saved && saved.length > pageSize ? saved[pageSize - 1].id : undefined;

  function changePage(pages: number[]) {
    clear();
    setExpanded(undefined);
    setCursors(pages);
  }

  return (
    <>
      {error && (
        <div className="task-row">
          <p role="alert" className="text-danger">{error}</p>
          <Button size="sm" variant="secondary" onPress={retry}>重新加载</Button>
        </div>
      )}
      {!runs && !error && <Spinner className="mx-auto" aria-label="正在读取运行记录" />}
      {runs?.length === 0 && <p className="task-empty">暂无运行记录</p>}
      {!!runs?.length && (
        <div className="task-history">
          <table className="task-table" aria-label={id ? "运行记录" : "最近运行"}>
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
      {(before || next) && (
        <nav aria-label="运行记录分页" className="flex items-center justify-center gap-3 text-sm">
          <Button size="sm" variant="secondary" isDisabled={!before} onPress={() => changePage(cursors.slice(0, -1))}>
            上一页
          </Button>
          <span className="text-muted" aria-live="polite">第 {cursors.length + 1} 页</span>
          <Button size="sm" variant="secondary" isDisabled={!next} onPress={() => next && changePage([...cursors, next])}>
            下一页
          </Button>
        </nav>
      )}
    </>
  );
}
