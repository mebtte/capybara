import { Alert } from "@heroui/react";

export function ConnectionWarning({ risk }: { risk: "reconnect" | "switch" | null }) {
  if (!risk) return null;
  return (
    <Alert status="warning" className="mb-2 gap-2 rounded-xl bg-warning-soft shadow-none">
      <Alert.Indicator />
      <Alert.Content>
        <Alert.Title>{risk === "switch" ? "管理页访问将受影响" : "WiFi 连接可能中断"}</Alert.Title>
        <Alert.Description className="text-foreground">
          {risk === "switch"
            ? "若正通过此 WiFi 管理路由器, 请先切换到有线 LAN 或其他有管理权限的 WiFi."
            : "若无法打开管理页, 请用网线连接路由器的 LAN 口后重试."}
        </Alert.Description>
      </Alert.Content>
    </Alert>
  );
}
