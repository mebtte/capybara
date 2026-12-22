import { request, responseError } from "./session.ts";
import type { Target } from "./tasks.ts";

// 系统页直接请求重启. 预设任务只提交用户确认时看到的任务 ID 和版本.
export async function rebootNow(task?: Target): Promise<true | null> {
  const response = task
    ? await request("/api/session/tasks/reboot", "POST", { id: task.id, revision: task.revision })
    : await request("/api/session/reboot", "POST");
  if (response.status === 401) return null;
  if (response.status !== 202) throw responseError(response, "rebootNow");
  return true;
}
