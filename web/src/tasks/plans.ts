import type { Plan } from "../api/tasks.ts";
import { validClock } from "../api/time.ts";

export const intervals = [1, 2, 3, 4, 5, 6, 10, 12, 15, 20, 30];
export const weekdays = ["周日", "周一", "周二", "周三", "周四", "周五", "周六"];
export const dayOrder = [1, 2, 3, 4, 5, 6, 0];
export const limit = 32;
export const pad = (n: number) => String(n).padStart(2, "0");
export const minutes = Object.fromEntries(Array.from({ length: 60 }, (_, n) => [n, `第 ${pad(n)} 分`]));
export type Rule = Plan & { time: string; day: number; days: number[]; interval: number };

export function newRule(): Rule {
  return {
    kind: "daily", enabled: true, time: "03:00", days: [1, 2, 3, 4, 5], day: 1, interval: 30, cron: "0 3 * * *",
  };
}

// 草稿保留每种频率的输入状态. 预览和保存始终提交同一份五字段表达式.
export function encode(rule: Rule): Plan {
  const { kind, enabled, days, day, interval, time } = rule;
  const [hour, minute] = time.split(":").map(Number);
  let cron = "";
  if (kind === "cron") cron = rule.cron.trim();
  else if (kind === "step") cron = `*/${interval} * * * *`;
  else if (time && (kind !== "week" || days.length)) {
    cron = [minute, kind === "hour" ? "*" : hour, kind === "month" ? day : "*", "*",
      kind === "week" ? days.join(",") : "*"].join(" ");
  }
  return { kind, enabled, cron };
}

export function decode(plan: Plan): Rule {
  const rule = { ...newRule(), ...plan };
  if (plan.kind === "cron") return rule;
  const fields = plan.cron.trim().split(/\s+/);
  const custom: Rule = { ...rule, kind: "cron" };
  if (fields.length !== 5) return custom;
  const [m, h, d, , dow] = fields;
  if (plan.kind === "step") {
    rule.interval = Number(m.slice(2));
    if (!intervals.includes(rule.interval)) return custom;
  } else {
    rule.time = pad(h === "*" ? 0 : Number(h)) + ":" + pad(Number(m));
    if (!validClock(rule.time)) return custom;
    if (plan.kind === "month") rule.day = Number(d);
    if (plan.kind === "week") rule.days = dow.split(",").map(Number);
  }
  // 无法用快捷控件精确还原时原样保留 Cron 表达式.
  return encode(rule).cron === plan.cron ? rule : custom;
}

export function toggle(days: number[], day: number) {
  return dayOrder.filter(n => n === day ? !days.includes(n) : days.includes(n));
}

function daysText(days: number[]) {
  if (days.length === 7) return "每天";
  if (days.join() === "1,2,3,4,5") return "周一至周五";
  if (days.join() === "6,0") return "周末";
  return days.map(day => weekdays[day]).join(" ");
}

export function describe(plan: Plan) {
  const { kind, time, days, day, interval, cron } = decode(plan);
  switch (kind) {
    case "daily": return "每天 " + time;
    case "week": return daysText(days) + " " + time;
    case "month": return `每月 ${day} 日 ${time}`;
    case "hour": return `每小时第 ${Number(time.slice(-2))} 分钟`;
    case "step": return `每 ${interval} 分钟`;
    case "cron": return cron;
  }
}

export function ruleProblem(rules: Rule[]) {
  if (rules.length > limit) return `最多可添加 ${limit} 条计划`;
  for (const [index, rule] of rules.entries()) {
    const prefix = `计划 ${index + 1} · `;
    if (rule.kind === "week" && !rule.days.length) return prefix + "请选择星期";
    if (rule.kind === "cron") {
      if (rule.cron.trim().split(/\s+/).length !== 5) return prefix + "请按 分 时 日 月 星期 填写 5 个字段";
      if (new TextEncoder().encode(rule.cron).length > 256) return prefix + "Cron 表达式最多 256 字节";
    } else if (rule.kind !== "step" && !validClock(rule.time)) {
      return prefix + "请设置运行时间";
    }
  }
  return "";
}
