import { Button, Spinner } from "@heroui/react";
import { useCallback, useState } from "react";
import type { Device } from "../api/devices";
import { deviceHistory, formatBytes } from "../api/traffic";
import { loadSetup, setupError, startSetup, type TrafficSetupExpectation } from "../api/trafficSetup";
import { Icon } from "../components/Icon";
import { ServiceSetup } from "../components/ServiceSetup";
import { TrafficArchiveWarning } from "./TrafficArchiveWarning";
import { defaultTrafficPeriodIndex } from "./trafficPeriods";
import { TrafficResetDialog } from "./TrafficResetDialog";
import { TrafficStorageWarning } from "./TrafficStorageWarning";
import { TrafficSummary } from "./TrafficSummary";
import type { DeviceList, SessionExpired } from "./useDeviceList";
import { DeviceTrafficFilter } from "./DeviceTrafficFilter";
import { useTraffic } from "./useTraffic";

// 把动作绑定到用户看到的服务状态, 每次重试都核对同一条件.
const actions: Record<number, { label: string; expected: TrafficSetupExpectation }> = {
  409: { label: "切换为按天统计", expected: "monthly" },
  412: { label: "修复配置", expected: "mismatch" },
  424: { label: "安装并启用", expected: "missing" },
  502: { label: "启动服务", expected: "stopped" },
};

export function DeviceTrafficPanel({ device, onChange, list }: { device: Device; onChange: SessionExpired; list: DeviceList }) {
  const [confirming, setConfirming] = useState(false);
  const { rate, data, failure, retry, refresh, reportFailure } = useTraffic(device.mac, onChange, confirming, device.online, list.scope);
  const [setupChanged, setSetupChanged] = useState(false);
  const refreshSetup = useCallback((state: "success" | "changed") => {
    setSetupChanged(state === "changed");
    retry();
  }, [retry]);
  const [selected, setSelected] = useState(defaultTrafficPeriodIndex);
  const reset = (
    <>
      <Button size="sm" variant="ghost" aria-label="重置流量统计" className="traffic-reset text-danger"
        onPress={() => setConfirming(true)}>重置统计</Button>
      {confirming && <TrafficResetDialog device={device} onChange={onChange} onClose={() => setConfirming(false)}
        onMismatch={error => { setConfirming(false); reportFailure(error); }}
        onRefresh={() => { setConfirming(false); retry(); }} />}
    </>
  );
  if (failure) {
    const action = actions[failure.status];
    const description = failure.status === 409 || failure.status === 424
      ? failure.text + ". 启用后按天统计, 路由器保留最近 90 天的记录."
      : failure.text;
    return action ? (
      <ServiceSetup key={action.expected} action={action.label} start={() => startSetup(action.expected)} check={loadSetup}
        description={setupChanged ? "服务状态已变化, 请重新确认. " + description : description}
        explain={setupError} onReady={refreshSetup} onChange={onChange} />
    ) : (
      <div className="flex flex-wrap items-center gap-3">
        <span className="text-danger">{failure.text}</span>
        <Button size="sm" variant="secondary" onPress={retry}>重新加载</Button>
        {/* 重置请求已受理时, 通过重新读取统计确认计数是否已保存. */}
        {failure.status !== 507 && reset}
      </div>
    );
  }
  if (!data) return <Spinner size="sm" className="mx-auto my-4" />;
  const history = deviceHistory(data, list.scope);
  const picker = <div className="mb-4"><DeviceTrafficFilter scope={list.scope} setScope={list.setScope} /></div>;
  if (!history) return (
    <>
      {picker}
      <p role="status" className="text-sm text-muted">
        暂无此分类的流量记录. 请检查 OpenWrt 的 nftables 双向计数支持.
      </p>
    </>
  );
  return (
    <>
      {picker}
      <div className="traffic">
        {device.online && (
          <div className="traffic-section">
            <h3>实时速率</h3>
            <dl className="traffic-values">
              <div><dt><Icon name="arrow" />下载</dt><dd>{rate ? formatBytes(rate.download) + "/s" : "采样中"}</dd></div>
              <div><dt><Icon name="arrow" />上传</dt><dd>{rate ? formatBytes(rate.upload) + "/s" : "采样中"}</dd></div>
            </dl>
          </div>
        )}
        <TrafficSummary title={<h3>流量统计</h3>} data={history} selected={selected} onSelect={setSelected} action={reset}
          includePartial={data.classified || list.scope !== "traffic"} />
        {data.meterUnavailable && <p className="col-span-full text-sm text-warning" role="status">
          暂时无法读取设备计数器, 当前仅展示已保存的流量.
        </p>}
        <p className="col-span-full text-xs text-muted">
          {data.classified ? <>
            {list.scope === "traffic" ? "总流量包含公网和局域网. 分类启用前的记录仅计入总流量." :
              "按通信对端地址分类, 路由器和本地 IPv4, IPv6 地址计入局域网."}
            {" "}硬件分载和交换机直连可能影响计数.
          </> : "当前使用 nlbwmon 的连接统计. 公网和局域网分类需要 OpenWrt 的 nftables 双向计数支持."}
        </p>
        {data.archiveIssue && <TrafficArchiveWarning issue={data.archiveIssue} refresh={refresh} onChange={onChange} />}
        {data.storage && <TrafficStorageWarning {...data.storage} />}
      </div>
    </>
  );
}
