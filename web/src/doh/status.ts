import type { DohState } from "../api/doh";

const status = {
  missing: ["未安装", "启用后, 独立的 DoH 服务随路由器启动."],
  disabled: ["已停用", "启用后, 使用路由器 DNS 的设备将通过 HTTPS 查询默认上游."],
  running: ["运行正常", "默认上游查询使用 HTTPS 加密. 路由器继续处理本地域名."],
  fallback: ["已回退", "加密 DNS 暂时不可用, 正在使用原系统 DNS. 每 30 秒复查, 上游恢复后将自动切回."],
  failed: ["解析异常", "加密 DNS 暂时不可用, 请测试上游连接."],
  stopped: ["服务停止", "DoH 服务已停止, 请重新启动."],
  conflict: ["配置冲突", "请先在 OpenWrt 核对现有 DNS 服务和上游配置."],
  pending: ["待处理", "请核对 OpenWrt 待应用的 DHCP 修改和设置页中的系统恢复进度."],
  mismatch: ["配置异常", "DoH 配置与运行状态有差异, 请核对后修复."],
} as const;

function stateColor(state: DohState["state"]) {
  if (state === "running") return "success";
  if (state === "disabled" || state === "missing") return "default";
  return state === "fallback" || state === "pending" ? "warning" : "danger";
}

// 概览和配置页都按最近一次检查结果展示当前服务状态.
export function dohStatus({ state, health, config }: DohState) {
  if (state === "running" && health?.results.every(row => row.reason)) {
    return { color: "warning", label: "正在复查", detail: "所有服务商本次检查失败, 正在复查连接." } as const;
  }
  const [label, description] = status[state];
  const detail = state === "missing" && config.enabled ? "DoH 组件缺失, 请重新安装或停用以恢复原系统 DNS." : description;
  return { color: stateColor(state), label, detail } as const;
}
