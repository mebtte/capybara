import { capacity } from "../format.ts";
import { readJSON, request, responseError, SessionError, validRequestId, withRequestId } from "./session.ts";

const endpoint = "/api/session/update";
const states = ["idle", "checking", "available", "latest", "downloading", "ready", "restarting", "failed"] as const;
const reasons = {
  no_release: "GitHub 暂无正式版本, 请稍后再检查",
  rate_limit: "GitHub 请求次数已达上限, 请稍后重试",
  release: "发布文件或校验信息异常, 请检查 GitHub 发布记录",
  incompatible: "仅支持从此前发布的最近 30 个正式版直接升级. 请先安装兼容的中间版本",
  conflict: "更新文件已被修改, 已保留相关文件. 请核对后重新检查更新",
  verification: "更新文件校验失败, 请重新下载",
  space: "存储空间不足, 请清理后重新检查更新",
  storage: "无法保存更新文件, 请检查剩余空间和目录权限",
  network: "连接 GitHub 失败, 请检查路由器网络后重试",
  proxy: "更新出口不可用, 请检查 Mihomo 服务与节点或更换出口后重试",
  restart: "服务重启失败, 请检查系统日志后重试",
  timeout: "更新超时, 请检查路由器网络后重试",
  rollback: "更新中断, 已自动恢复原版本",
  install: "安装更新失败, 请检查系统日志后重试",
};

const targets = { shared: "路由器", program: "程序分区", database: "数据库分区" };
interface UpdateSpace {
  target: keyof typeof targets;
  requiredBytes: number;
  availableBytes: number;
}

export type UpdateCommand = { action: "check"; target?: string } | { action: "download"; version: string; target?: string }
  | { action: "restart"; version: string };
export interface UpdateStatus {
  current: string;
  supported: boolean;
  state: typeof states[number];
  latest?: string;
  size?: number;
  downloaded?: number;
  reason?: keyof typeof reasons;
  space?: UpdateSpace;
  requestId?: string;
}

export function updateError({ reason, requestId, space, latest }: UpdateStatus) {
  if (reason === "incompatible") {
    return withRequestId(`版本不兼容. ${latest ? `${latest} ` : "目标版本"}${reasons.incompatible}`, requestId);
  }
  if (reason === "space" && space) {
    const required = capacity(space.requiredBytes, Math.ceil);
    const available = capacity(space.availableBytes, Math.floor);
    return withRequestId(`${targets[space.target]}存储空间不足. 需要 ${required}, 检查时可用 ${available}. 请清理后重新检查更新`, requestId);
  }
  return reason ? withRequestId(reasons[reason], requestId) : "";
}

function version(value?: string): value is string {
  return typeof value === "string" && /^\d+\.\d+\.\d+$/.test(value);
}

function validStatus(data: UpdateStatus) {
  if (!states.includes(data?.state) || typeof data.supported !== "boolean"
    || (data.current !== "" && !version(data.current))) return false;
  if (data.latest !== undefined && !version(data.latest)) return false;
  if (["available", "downloading", "ready", "restarting"].includes(data.state) && !data.latest) return false;
  if (data.state === "failed" && !data.reason) return false;
  if (data.reason === "incompatible" && data.state !== "failed") return false;
  if (data.reason !== undefined && (typeof data.reason !== "string" || !Object.hasOwn(reasons, data.reason))) return false;
  const { space } = data;
  if (data.reason === "space") {
    if (data.state !== "failed" || !space || typeof space.target !== "string" || !Object.hasOwn(targets, space.target)
      || !Number.isSafeInteger(space.requiredBytes) || !Number.isSafeInteger(space.availableBytes)
      || space.availableBytes < 0 || space.requiredBytes <= space.availableBytes) return false;
  } else if (space !== undefined) return false;
  if (data.size !== undefined && (!Number.isSafeInteger(data.size) || data.size <= 0)) return false;
  return data.downloaded === undefined || (Number.isSafeInteger(data.downloaded)
    && data.downloaded >= 0 && data.size !== undefined && data.downloaded <= data.size);
}

// 检查和下载绑定用户看到的出口 ID. 重启只确认已校验的本地版本.
export async function updateStatus(command?: UpdateCommand, signal?: AbortSignal): Promise<UpdateStatus | null> {
  let body: UpdateCommand | undefined;
  if (command) {
    const { action } = command;
    if (action !== "check" && (!["download", "restart"].includes(action) || !version(command.version))) {
      throw new SessionError(400, "update");
    }
    if (action === "restart") body = { action, version: command.version };
    else {
      const target = command.target || undefined;
      if (command.target !== undefined && typeof command.target !== "string") throw new SessionError(400, "update");
      body = action === "check" ? { action, target } : { action, version: command.version, target };
    }
  }
  const response = await request(endpoint, body ? "POST" : "GET", body, signal);
  if (response.status === 401) return null;
  if (response.status !== (body ? 202 : 200)) throw responseError(response, "update");
  const data = await readJSON<UpdateStatus>(response, "update");
  if (!validStatus(data)) throw responseError(response, "update", 0);
  if (!validRequestId(data.requestId)) delete data.requestId;
  return data;
}
