import { Button, Modal } from "@heroui/react";
import { useState } from "react";
import { confirmedTraffic, formatBytes, type TrafficHistory } from "../api/traffic";
import { wiFiTrafficScopes, type WiFiConfig, type WiFiNetwork } from "../api/wifi";
import { Icon } from "../components/Icon";
import { defaultTrafficPeriodIndex } from "../devices/trafficPeriods";
import { TrafficSummary } from "../devices/TrafficSummary";
import { usageLabel, usageNote, WiFiTrafficFilter, type TrafficFilter } from "./WiFiTrafficFilter";

interface Props {
  network: WiFiNetwork;
  filter: TrafficFilter;
}

// 详情沿用列表的轮询数据, 每次打开从近 7 天开始, 刷新时保留当前选择.
function Details({ network, filter, history }: Props & { history?: TrafficHistory }) {
  const [selected, setSelected] = useState(defaultTrafficPeriodIndex);
  const sampled = history && history.states[selected] !== "loading";
  const picker = <WiFiTrafficFilter {...filter} />;
  return (
    <Modal.Dialog className="wifi-traffic-dialog">
      <Modal.Header className="flex-row items-center justify-between">
        <div className="flex min-w-0 flex-wrap items-baseline gap-x-3 gap-y-1">
          <Modal.Heading>WiFi 流量</Modal.Heading>
          <bdi className="text-sm text-muted whitespace-pre-wrap wrap-anywhere">{network.ssid}</bdi>
        </div>
        <Button isIconOnly slot="close" variant="ghost" aria-label="关闭"><Icon name="close" /></Button>
      </Modal.Header>
      <Modal.Body className="text-foreground">
        {sampled ? (
          <TrafficSummary data={history} title={picker}
            selected={selected} onSelect={setSelected} includePartial />
        ) : <>
          {picker}
          <p role="status" className="text-sm">
            {history ? "等待首次采样, 采样后自动刷新." : filter.scope === "traffic"
              ? "此热点暂无总流量记录."
              : "此热点暂无该分类的流量记录. 请检查热点运行状态和 OpenWrt 的 nftables 双向计数支持."}
          </p>
        </>}
        <p className="text-balance text-xs text-muted">{usageNote(filter.scope, !!network.secondary)}</p>
      </Modal.Body>
    </Modal.Dialog>
  );
}

export function WiFiTraffic({ network, config, filter }: Props & { config: WiFiConfig }) {
  const history = config[filter.scope]?.[network.id];
  // 单个分类暂缺时仍可从详情切换到其他分类.
  const available = wiFiTrafficScopes.some(key => config[key]?.[network.id]);
  const label = usageLabel(filter.scope);
  const state = history?.states[defaultTrafficPeriodIndex];
  const value = state && confirmedTraffic(state, history?.totals[defaultTrafficPeriodIndex]);
  const amount = value ? formatBytes(value.upload + value.download) : "—";
  const note = state ? { ready: "", incomplete: "数据不完整", loading: "等待采样" }[state] : "暂无数据";
  return (
    <Modal>
      <Button size="sm" variant="ghost" className="wifi-traffic" isDisabled={!available}
        aria-label={[network.ssid, label, amount, note].filter(Boolean).join(" ")}>
        <span className="wifi-traffic-label"><Icon name="exchange" />{label}</span>
        <span className="flex items-center gap-1">{amount}{available && <Icon name="chevron" />}</span>
        {note && <span className="text-xs text-muted">{note}</span>}
      </Button>
      <Modal.Backdrop>
        <Modal.Container placement="center" size="lg" scroll="inside">
          <Details network={network} filter={filter} history={history} />
        </Modal.Container>
      </Modal.Backdrop>
    </Modal>
  );
}
