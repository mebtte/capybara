import { readJSON, request, responseError } from "./session.ts";

export const interpreters = { sh: "/bin/sh", bash: "/bin/bash", python3: "/usr/bin/python3" };
export const frequencies = { daily: "每天", week: "每周", month: "每月", hour: "每小时", step: "每隔", cron: "Cron" };
export const statuses = {
  running: "运行中", success: "成功", failed: "失败", timeout: "超时", skipped: "已跳过", interrupted: "已中断",
};

export type Plan = { kind: keyof typeof frequencies; enabled: boolean; cron: string };
export type Interpreter = keyof typeof interpreters;
type Script = { action?: never; interpreter: Interpreter; timeout: number };
type Preset = { action: "reboot" };
type Schedule = { name: string; plans: Plan[] };
export type Definition = Schedule & (Preset | (Script & { code: string }));

export type Run = {
  id: number;
  taskId: string;
  name: string;
  trigger: "manual" | "scheduled";
  startedAt: number;
  durationMs: number | null;
  status: keyof typeof statuses;
  exitCode: number | null;
};

export type Target = { id: string; revision: string };
export type TaskUpdate = Target & Definition & { timezone: string };
type State = Target & { next: number[]; last: Run | null; missingAction?: boolean };
export type Summary = State & Schedule & (Script | Preset);
export type Task = State & TaskUpdate;
export type ScriptTask = Extract<Task, { code: string }>;
export type Snapshot = {
  time: number;
  timezone: string;
  interpreters: Interpreter[];
  cronIssue?: "missing" | "stopped";
  tasks: Summary[];
};
export type Preview = Pick<Snapshot, "time" | "timezone"> & { next: number[] };
type Requests = {
  detail: { id: string };
  save: TaskUpdate;
  delete: Target & { backupRevision: string };
  run: Target;
  repair: Target;
  history: { id: string; before?: number; limit?: number };
  output: { id: string; runId: number };
  preview: { plans: Plan[] };
};
type Results = {
  detail: Task;
  save: { id: string };
  run: Run;
  repair: true;
  delete: true;
  history: Run[];
  output: { output: string };
  preview: Preview;
};

const endpoint = "/api/session/tasks";
export class PlanError extends Error {}
export type TaskEndpoint = typeof endpoint | `${typeof endpoint}/${keyof Requests}`;
export type TaskCommand = Requests[keyof Requests];

function text(value: unknown) {
  return typeof value === "string" && value.length > 0;
}

function validTime(value: number) {
  return Number.isFinite(value) && Number.isFinite(new Date(value * 1000).valueOf());
}

function validRun(run: Run) {
  return Number.isSafeInteger(run?.id) && run.id > 0 && text(run.taskId) && text(run.name) && validTime(run.startedAt)
    && ["manual", "scheduled"].includes(run.trigger) && Object.hasOwn(statuses, run.status)
    && (run.durationMs == null || Number.isFinite(run.durationMs)) && (run.exitCode == null || Number.isInteger(run.exitCode));
}

function validNext(next: number[]) {
  return Array.isArray(next) && next.every(validTime);
}

function validSummary(task: Summary) {
  return /^[0-9a-f]{32}$/.test(task?.id) && /^[0-9a-f]{64}$/.test(task.revision)
    && text(task.name) && validNext(task.next) && (!task.last || validRun(task.last))
    && (task.action === "reboot"
      ? !("code" in task || "interpreter" in task || "timeout" in task)
        && (task.missingAction === undefined || typeof task.missingAction === "boolean")
      : task.action === undefined && Object.hasOwn(interpreters, task.interpreter) && Number.isInteger(task.timeout))
    && Array.isArray(task.plans) && task.plans.every(p => Object.hasOwn(frequencies, p?.kind) && typeof p.enabled === "boolean" && text(p.cron));
}

export async function loadTasks(signal: AbortSignal) {
  const response = await request(endpoint, "GET", undefined, signal);
  if (response.status === 401) return null;
  if (!response.ok) throw responseError(response, "tasks");
  const data = await readJSON<Snapshot>(response, "tasks");
  if (!validTime(data?.time) || !text(data.timezone) || !Array.isArray(data.interpreters)
    || !data.interpreters.every(i => Object.hasOwn(interpreters, i))
    || !Array.isArray(data.tasks) || !data.tasks.every(validSummary)
    || (data.cronIssue && !["missing", "stopped"].includes(data.cronIssue))) throw responseError(response, "tasks", 0);
  return data;
}

const valid: { [K in keyof Requests]: (data: Results[K], body: Requests[K]) => boolean } = {
  detail: task => validSummary(task) && (task.action === "reboot" || typeof task.code === "string") && text(task.timezone),
  save: data => text(data?.id),
  run: validRun,
  repair: result => result === true,
  delete: result => result === true,
  history: (runs, { id, before, limit }) => Array.isArray(runs) && runs.length <= (limit ?? (id ? 100 : 30))
    && runs.every((run, index) => validRun(run) && (!id || run.taskId === id)
      && run.id < (index ? runs[index - 1].id : before ?? Infinity)),
  output: data => typeof data?.output === "string",
  preview: data => validTime(data?.time) && text(data.timezone) && validNext(data.next),
};

// 保存, 删除和修复可能重载 cron. 手动执行仅提交一次, 连接中断时由运行历史核对.
export async function taskRequest<K extends keyof Requests>(
  action: K, body: Requests[K], signal?: AbortSignal,
): Promise<Results[K] | null> {
  const timeout = ["save", "delete", "repair"].includes(action) ? 60_000 : 15_000;
  const response = await request(`${endpoint}/${action}`, "POST", body, signal ?? AbortSignal.timeout(timeout));
  if (response.status === 401) return null;
  // 预览解析器只返回计划编号和字段校验提示, 其它错误沿用本地文案.
  if (action === "preview" && response.status === 400) {
    const data = await response.json().catch(() => null);
    if (typeof data?.error === "string" && /^计划 [1-9]\d?: [^\p{Cc}]{1,120}$/u.test(data.error)) {
      throw new PlanError(data.error);
    }
  }
  if (!response.ok) throw responseError(response, "tasks");
  const result = response.status === 204 ? true as Results[K] : await readJSON<Results[K]>(response, "tasks");
  if (!valid[action](result, body)) throw responseError(response, "tasks", 0);
  return result;
}
