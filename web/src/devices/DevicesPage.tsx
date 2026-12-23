import { Button, Card, Modal } from "@heroui/react";
import { useState } from "react";
import type { Device } from "../api/devices";
import { Icon } from "../components/Icon";
import { DeviceAliasDialog } from "./DeviceAliasDialog";
import { DeviceBlocksDialog } from "./DeviceBlocksDialog";
import { DeviceForgetDialog } from "./DeviceForgetDialog";
import { DeviceHostnameDialog } from "./DeviceHostnameDialog";
import { DeviceIPDialog } from "./DeviceIPDialog";
import { DeviceDetailsDialog, type DeviceAction } from "./DeviceDetailsDialog";
import { DeviceTable } from "./DeviceTable";
import { useDeviceRates } from "./useDeviceRates";
import type { DeviceList, SessionExpired } from "./useDeviceList";

const time = new Intl.DateTimeFormat("zh-CN", { timeStyle: "medium", hourCycle: "h23" });

function DeviceTools({ list }: { list: DeviceList }) {
  return (
    <div className="device-tools">
      <Button variant="secondary" aria-haspopup="dialog" onPress={() => list.setOfflineOpen(true)}>
        <Icon name="clock" />离线设备
        {list.offline && <small>{list.offline.length}</small>}
      </Button>
      <Button variant="secondary" aria-haspopup="dialog" onPress={() => list.showBlocks("list")}>
        <Icon name="block" />黑名单
      </Button>
    </div>
  );
}

export function DeviceActions({ list }: { list: DeviceList }) {
  return (
    <div className="status-actions">
      {list.updated && <time dateTime={list.updated.toISOString()}>{time.format(list.updated)} 更新</time>}
      <DeviceTools list={list} />
      <Button variant="secondary" aria-label="刷新" isPending={list.busy} onPress={() => { list.refresh(); list.blocks.retry(); }}>
        <Icon name="refresh" /><span>刷新</span>
      </Button>
    </div>
  );
}

export function DevicesPage({ list, onChange }: { list: DeviceList; onChange: SessionExpired }) {
  // 详情按 MAC 跟随最新快照, 跨列表重连时也能继续查看. 编辑表单另存打开时的原值.
  const [selected, setSelected] = useState<string>();
  const device = selected ? list.rows?.find(row => row.mac === selected) : undefined;
  if (selected && !device) setSelected(undefined);
  const [editing, setEditing] = useState<{ device: Device; field: DeviceAction }>();
  const rates = useDeviceRates(!!list.online?.length && !device && !editing && !list.offlineOpen && !list.blockTarget, onChange, list.scope);
  function backToList() {
    setEditing(undefined);
    setSelected(undefined);
  }
  return (
    <>
      <Card className="device-list">
        <DeviceTools list={list} />
        <DeviceTable list={list} onOpen={setSelected} rows={list.online} rates={rates} />
      </Card>
      {/* 离线弹窗保持挂载, 关闭详情后保留原有筛选和滚动位置. */}
      {list.offlineOpen && (
        <Modal.Backdrop isOpen onOpenChange={list.setOfflineOpen}>
          <Modal.Container placement="center" size="lg" scroll="inside">
            <Modal.Dialog className="offline-devices">
              <Modal.Header><Modal.Heading>离线设备</Modal.Heading></Modal.Header>
              <Modal.Body className="text-foreground">
                <div className="device-list">
                  <DeviceTable list={list} onOpen={setSelected} rows={list.offline} offline />
                  <p className="text-xs text-muted">
                    离线超过 180 天后, 自动清除连接记录, 别名, 设备名, 固定 IP, 代理设置和限速. 拉黑期间永久保留设备记录和配置. 流量统计单独保留 90 天.
                  </p>
                </div>
              </Modal.Body>
              <Modal.Footer>
                <Button variant="secondary" isPending={list.busy} onPress={list.refresh}>刷新</Button>
                <Button onPress={() => list.setOfflineOpen(false)}>关闭</Button>
              </Modal.Footer>
            </Modal.Dialog>
          </Modal.Container>
        </Modal.Backdrop>
      )}
      {device && <DeviceDetailsDialog key={device.mac} device={device} list={list} onChange={onChange}
        edit={field => setEditing({ device, field })} onClose={() => { setSelected(undefined); list.refresh(); }} />}
      {editing?.field === "alias" && <DeviceAliasDialog device={editing.device} onSaved={list.applyAlias} onChange={onChange}
        onClose={() => setEditing(undefined)} />}
      {editing?.field === "hostname" && <DeviceHostnameDialog device={editing.device} onRefresh={list.refresh} onChange={onChange}
        onClose={() => setEditing(undefined)} />}
      {editing?.field === "ip" && <DeviceIPDialog device={editing.device} onRefresh={list.refresh} onChange={onChange}
        onClose={() => setEditing(undefined)} />}
      {editing?.field === "forget" && <DeviceForgetDialog device={editing.device} list={list} onChange={onChange} onReturn={backToList}
        onClose={() => setEditing(undefined)} />}
      {list.blockTarget && <DeviceBlocksDialog list={list} target={list.blockTarget} />}
    </>
  );
}
