import { Button, Card } from "@heroui/react";
import { Icon } from "../components/Icon";
import { date } from "../format";
import { CustomRules } from "./CustomRules";
import { UpdateOutlet } from "./UpdateOutlet";
import type { ProxyPanel } from "./useProxy";

export function Rules({ panel }: { panel: ProxyPanel }) {
  const { state: { rules, service }, busy, save } = panel;
  return (
    <>
      <Card className="proxy-card">
        <div className="proxy-line justify-between">
          <Card.Title><Icon name="globe" />智能分流</Card.Title>
          <Button size="sm" variant="secondary" isDisabled={busy || !service.running}
            onPress={() => save({ action: "refresh-rules", revision: rules.updateRevision })}><Icon name="refresh" />更新规则库</Button>
        </div>
        <p>中国大陆域名和 IP 使用直连, 其余公网请求使用设备指定的代理出口.</p>
        <p className="text-muted">上次更新 {date(rules.updatedAt)} · {service.running ? "每天自动更新" : "启动代理服务后更新"}</p>
        {rules.error && <p className="text-danger">{rules.error}</p>}
        <UpdateOutlet panel={panel} purpose="rules" />
      </Card>
      <CustomRules panel={panel} />
    </>
  );
}
