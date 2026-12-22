import { Button, Chip, Spinner } from "@heroui/react";
import { useState } from "react";
import type { Device } from "../api/devices";
import { formatMbps, loadLimits, saveLimit, type DeviceLimit } from "../api/limits";
import { message, SessionError } from "../api/session";
import { useSetting } from "../hooks/useSetting";
import { LimitDialog } from "./LimitDialog";
import type { SessionExpired } from "./useDeviceList";

function speed(value = 0) {
  return value ? formatMbps(value) + " Mbps" : "不限";
}

export function DeviceLimitsPanel({ device, onChange }: { device: Device; onChange: SessionExpired }) {
  // 打开设备详情时单独读取限速配置, 流量统计服务的可用性由统计区域处理.
  const { saved, apply, invalidate, error, retry } = useSetting(loadLimits, onChange);
  const [editing, setEditing] = useState<{ limit?: DeviceLimit }>();
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState("");
  const limit = saved?.limits.find(row => row.mac === device.mac && (row.upload || row.download));

  function edit(open: boolean) {
    setFailure("");
    setEditing(open ? { limit } : undefined);
  }

  async function save(upload: number, download: number) {
    if (busy) return;
    setBusy(true);
    setFailure("");
    try {
      // 弹窗使用打开时的快照, 一键取消使用面板当前展示的速率.
      const before = editing ? editing.limit : limit;
      const expected = before ?? { mac: device.mac, upload: 0, download: 0 };
      apply(await saveLimit({ mac: device.mac, upload, download }, expected));
      setEditing(undefined);
    } catch (cause) {
      if (cause instanceof SessionError && (cause.status === 409 || cause.status === 412)) {
        setEditing(undefined);
        invalidate(cause);
        return;
      }
      setFailure(message(cause));
    } finally {
      setBusy(false);
    }
  }

  return (
    <section className="device-limits">
      <div className="limit-row">
        <h3>设备限速</h3>
        {error ? (
          <>
            <span className="text-danger">{error}</span>
            <Button size="sm" variant="secondary" onPress={retry}>重新加载</Button>
          </>
        ) : !saved ? <Spinner size="sm" /> : !limit && !saved.active ? (
          <>
            <span className="text-muted">限速状态待确认</span>
            <Button size="sm" variant="secondary" onPress={retry}>重新加载</Button>
          </>
        ) : (
          <>
            {limit && !saved.active && <Chip size="sm" variant="soft" color="danger">未生效</Chip>}
            <dl className="limit-values">
              <div><dt>下载</dt><dd>{speed(limit?.download)}</dd></div>
              <div><dt>上传</dt><dd>{speed(limit?.upload)}</dd></div>
            </dl>
            <div className="limit-actions">
              {limit && (
                <Button size="sm" variant="ghost" isPending={busy && !editing}
                  onPress={() => save(0, 0)}>取消限速</Button>
              )}
              <Button size="sm" variant="secondary" isDisabled={busy}
                onPress={() => edit(true)}>{limit ? "修改限速" : "设置限速"}</Button>
            </div>
          </>
        )}
      </div>
      {saved?.offloading && <p className="text-muted">已开启流量分载, 可能影响限速效果.</p>}
      {failure && !editing && <p className="text-danger">{failure}</p>}
      {saved && editing && <LimitDialog device={device} limit={editing.limit} active={saved.active}
        offloading={saved.offloading} busy={busy} error={failure} onSave={save} onClose={() => edit(false)} />}
    </section>
  );
}
