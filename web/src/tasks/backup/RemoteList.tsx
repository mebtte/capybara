import { Button, Chip } from "@heroui/react";
import type { RemoteTask } from "../../api/taskBackup";
import { interpreters } from "../../api/tasks";
import { describe } from "../plans";

function schedule(task: RemoteTask) {
  const [first, ...rest] = task.plans;
  if (!first) return "仅手动";
  return describe({ ...first, enabled: false }) + (rest.length ? " 等 " + task.plans.length + " 条计划" : "");
}

export function RemoteList({ tasks, review }: { tasks: RemoteTask[]; review: (task: RemoteTask) => void }) {
  if (!tasks.length) return <p className="py-6 text-center text-muted">暂无远程任务</p>;
  return (
    <ul className="divide-y divide-separator">
      {tasks.map(task => {
        const label = task.local ? "查看" : "Review";
        const kind = task.action === undefined ? interpreters[task.interpreter]
          : task.action === "reboot" ? "预设 · 重启路由器" : "预设 · " + task.action;
        return (
          <li key={task.id} className="flex items-center justify-between gap-3 py-3">
            <div className="min-w-0">
              <div className="flex flex-wrap items-center gap-2">
                <bdi className="font-medium">{task.name}</bdi>
                <Chip size="sm" variant="secondary" color={task.local ? "default" : "accent"}>
                  {task.local ? "本地已存在" : "仅远程"}
                </Chip>
              </div>
              <p className="mt-1 text-muted">{kind} · {schedule(task)}</p>
              {task.action && task.action !== "reboot" && <p className="text-danger">当前版本暂不支持此预置任务.</p>}
            </div>
            <Button size="sm" variant="secondary" className="shrink-0"
              aria-label={label + " " + task.name} onPress={() => review(task)}>{label}</Button>
          </li>
        );
      })}
    </ul>
  );
}
