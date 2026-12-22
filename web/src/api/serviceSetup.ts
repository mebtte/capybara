import { readJSON, responseError, validRequestId } from "./session.ts";

export type ServiceSetupStatus<Reason extends string = string> = {
  state: "idle" | "running" | "success" | "failed" | "changed";
  reason: Reason;
  requestId?: string;
};

// 安装和归档修复共用进度协议. 每个任务独立校验原因代码, 只显示本地文案.
export async function readSetup<Reason extends string>(
  response: Response,
  expected: 200 | 202,
  action: "trafficSetup" | "trafficArchive" | "doh",
  reasons: Record<Reason, string>,
): Promise<ServiceSetupStatus<Reason> | null> {
  if (response.status === 401) return null;
  if (response.status !== expected) throw responseError(response, action);
  const data = await readJSON<ServiceSetupStatus<Reason>>(response, action);
  if (!["idle", "running", "success", "failed", "changed"].includes(data?.state)
    || typeof data.reason !== "string" || !Object.hasOwn(reasons, data.reason)) {
    throw responseError(response, action, 0);
  }
  const status: ServiceSetupStatus<Reason> = { state: data.state, reason: data.reason };
  if (validRequestId(data.requestId)) status.requestId = data.requestId;
  return status;
}
