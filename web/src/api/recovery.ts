import { isRevision } from "./revision.ts";
import { readJSON, request, responseError, SessionError } from "./session.ts";

const endpoint = "/api/session/recovery";
const ids = ["wifi", "timezone", "limits", "reboot", "tasks", "archive", "update", "installation", "proxy", "doh",
  "device-hostname", "device-ip", "device-cleanup", "rules-sync", "dns-rules", "status-history"] as const;

export interface RecoveryTask {
  id: typeof ids[number];
  state: "waiting" | "running" | "blocked";
  reason?: string;
  path?: string;
}

export type RecoveryStatus = { revision: string; tasks: RecoveryTask[] };
export type RecoveryCommand = { id: RecoveryTask["id"]; expected: string };

function validTask(task: RecoveryTask) {
  if (!ids.includes(task?.id) || !["waiting", "running", "blocked"].includes(task.state)) return false;
  if (task.reason === undefined && task.path === undefined) return true;
  // 迁移暂停时展示服务端核对的安装路径. 新增原因码沿用通用提示.
  if (task.id !== "installation" || task.state !== "blocked") return false;
  if (task.reason !== undefined && typeof task.reason !== "string") return false;
  return task.path === undefined || (typeof task.path === "string" && task.path.startsWith("/")
    && task.path.slice(1).split("/").every(name => /^[\w.-]+$/.test(name) && name !== "." && name !== ".."));
}

async function readStatus(response: Response, expected: number) {
  if (response.status === 401) return null;
  if (response.status !== expected) throw responseError(response, "recovery");
  const data = await readJSON<RecoveryStatus>(response, "recovery");
  if (!isRevision(data?.revision) || !Array.isArray(data.tasks) || data.tasks.length > ids.length
    || !data.tasks.every(validTask) || new Set(data.tasks.map(task => task.id)).size !== data.tasks.length) {
    throw responseError(response, "recovery", 0);
  }
  return data;
}

export async function loadRecovery(signal: AbortSignal) {
  return readStatus(await request(endpoint, "GET", undefined, signal), 200);
}

export async function retryRecovery(id: RecoveryTask["id"], expected: string, signal: AbortSignal) {
  if (!ids.includes(id) || !isRevision(expected)) throw new SessionError(400, "recovery");
  return readStatus(await request(endpoint, "POST", { id, expected }, signal), 202);
}
