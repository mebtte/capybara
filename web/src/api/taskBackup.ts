import { isRevision } from "./revision.ts";
import { request, SessionError } from "./session.ts";
import { frequencies, interpreters, type Interpreter, type Plan, type Target } from "./tasks.ts";
import { readWebDAV } from "./webdav.ts";

export type RemoteTask = Target & {
  name: string;
  local: boolean;
  plans: Omit<Plan, "enabled">[];
} & ({ action: string } | { action?: never; code: string; interpreter: Interpreter; timeout: number });

function validRemote(task: RemoteTask) {
  if (!isRevision(task?.id) || !isRevision(task.revision) || typeof task.local !== "boolean"
    || typeof task.name !== "string" || !task.name.trim() || !Array.isArray(task.plans) || task.plans.length > 32
    || !task.plans.every(plan => Object.hasOwn(frequencies, plan?.kind) && typeof plan.cron === "string"
      && !!plan.cron && !("enabled" in plan))) return false;
  // 将新版本预置动作交给列表提示, 预置任务与脚本各自校验独立字段.
  if (task.action !== undefined) return typeof task.action === "string" && !!task.action
    && !("code" in task || "interpreter" in task || "timeout" in task);
  return typeof task.code === "string" && !!task.code.trim() && Object.hasOwn(interpreters, task.interpreter)
    && Number.isInteger(task.timeout) && task.timeout >= 1 && task.timeout <= 1440;
}

export async function loadRemoteTasks(signal: AbortSignal) {
  const response = await request("/api/session/tasks/remote", "POST", {}, signal);
  return readWebDAV<{ tasks: RemoteTask[] }>(response, data => Array.isArray(data?.tasks)
    && data.tasks.every(validRemote) && new Set(data.tasks.map(task => task.id)).size === data.tasks.length);
}

// 提交核对时的单条版本和时区. 脚本, 解释器和计划由路由器重新读取并验证.
export async function restoreTask({ id, revision, local, action }: RemoteTask, timezone: string) {
  if (local || (action !== undefined && action !== "reboot") || !isRevision(id) || !isRevision(revision) || !timezone) {
    throw new SessionError(400, "tasks");
  }
  const body = { id, revision, timezone };
  const response = await request("/api/session/tasks/restore", "POST", body, AbortSignal.timeout(60_000));
  return readWebDAV<{ id: string }>(response, result => result?.id === id);
}
