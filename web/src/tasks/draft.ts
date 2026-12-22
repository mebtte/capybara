import type { Definition, Interpreter, Snapshot, Summary, Task, TaskUpdate } from "../api/tasks.ts";
import { decode, encode, type Rule } from "./plans.ts";

type Script = { action?: never; code: string; interpreter: Interpreter; timeout: string };
export type Fields = { name: string; plans: Rule[] } & (Script | { action: "reboot" });
export type Draft = { base?: Task; timezone: string; initial: Fields; fields: Fields };

export function edit(timezone: string, source?: Task | "reboot"): Draft {
  const task = source === "reboot" ? undefined : source;
  const fields: Fields = source === "reboot" || task?.action === "reboot" ? {
    action: "reboot", name: task?.name ?? "重启路由器",
    plans: task?.plans.map(decode) ?? [decode({ kind: "daily", cron: "0 4 * * *", enabled: false })],
  } : {
    name: task?.name ?? "", code: task?.code ?? "", interpreter: task?.interpreter ?? "sh",
    timeout: String(task?.timeout ?? 10), plans: task?.plans.map(decode) ?? [],
  };
  return { base: task, timezone: task?.timezone ?? timezone, initial: fields, fields };
}

// 内置动作由路由器执行, 只提交动作标识及用户核对过的名称和计划.
export function definition({ fields, base, timezone }: Draft): TaskUpdate {
  const target = {
    id: base?.id ?? "", revision: base?.revision ?? "", timezone, name: fields.name.trim(), plans: fields.plans.map(encode),
  };
  return fields.action ? { ...target, action: fields.action }
    : { ...target, code: fields.code, interpreter: fields.interpreter, timeout: Number(fields.timeout) };
}

export function changed({ initial, fields }: Draft) {
  if (initial === fields) return false;
  if (!initial.action && !fields.action &&
    (initial.code !== fields.code || initial.timeout !== fields.timeout || initial.interpreter !== fields.interpreter)) return true;
  return initial.name !== fields.name || initial.action !== fields.action
    || JSON.stringify(initial.plans.map(encode)) !== JSON.stringify(fields.plans.map(encode));
}

export function sameDefinition(task: Task, target: Definition) {
  if (task.name !== target.name || task.action !== target.action || task.plans.length !== target.plans.length) return false;
  if (!task.action && !target.action &&
    (task.interpreter !== target.interpreter || task.timeout !== target.timeout || task.code !== target.code)) return false;
  return task.plans.every(({ kind, cron, enabled }, i) => {
    const p = target.plans[i];
    return p.kind === kind && p.cron === cron && p.enabled === enabled;
  });
}

export function problem(fields: Fields, snapshot: Snapshot, base?: Summary) {
  const { name, plans } = fields;
  if (!name.trim()) return "请输入任务名称";
  if ([...name.trim()].length > 80) return "任务名称最多 80 个字符";
  if (/\p{Cc}/u.test(name.trim())) return "请移除任务名称中的控制字符";
  if (fields.action) return base?.missingAction && plans.some(p => p.enabled) ? "缺少 ubus, 请关闭全部计划" : "";
  const { code, interpreter, timeout } = fields;
  if (!code.trim()) return "请输入脚本内容";
  if (code.includes("\0")) return "请移除脚本中的空字符";
  if (new TextEncoder().encode(code).length > 65536) return "脚本内容最多 64 KiB";
  // 解释器被卸载后仍可关闭该任务的计划, 保留已有脚本和解释器.
  if (!snapshot.interpreters.includes(interpreter)) {
    if (base?.action || base?.interpreter !== interpreter) return "请选择已安装的解释器";
    if (plans.some(p => p.enabled)) return "请选择已安装的解释器或关闭全部计划";
  }
  if (!Number.isInteger(Number(timeout)) || Number(timeout) < 1 || Number(timeout) > 1440) {
    return "超时时间为 1 到 1440 分钟的整数";
  }
  return "";
}
