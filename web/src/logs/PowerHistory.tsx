import { Button, Chip, Modal, Spinner } from "@heroui/react";
import { loadPowerHistory, runningSeconds, type PowerCycle } from "../api/power";
import { Icon } from "../components/Icon";
import { clockDuration } from "../format";
import { useRouterClock } from "../hooks/useRouterClock";
import { useSetting } from "../hooks/useSetting";
import type { OnExpire } from "./useLogs";

function Timestamp({ value }: { value: string }) {
  // 直接展示设备当地时间, 避免按浏览器所在时区再次换算.
  return <time dateTime={value}>{value.slice(0, 10)} {value.slice(11, 19)}</time>;
}

function CycleRow({ cycle, now }: { cycle: PowerCycle; now?: number }) {
  // 服务日志读取失败时仍展示历史记录. 当前运行时长只用路由器报告的时间计算.
  const seconds = cycle.current && now === undefined ? null : runningSeconds(cycle, now ?? 0);
  return (
    <tr>
      <td data-label="开机时间">
        <div className="power-start">
          <Timestamp value={cycle.started} />
          {cycle.current && <Chip size="sm" color="success" variant="secondary">本次开机</Chip>}
        </div>
      </td>
      <td data-label="关机时间">
        {cycle.stopped ? <Timestamp value={cycle.stopped} />
          : <span className="text-muted">{cycle.current ? "-" : "未记录"}</span>}
      </td>
      <td data-label="运行时长">{seconds === null ? "-" : clockDuration(seconds)}</td>
    </tr>
  );
}

// 在弹窗内挂载, 每次打开时读取最新记录, 关闭时取消在途请求.
function HistoryTable({ now, onChange }: { now?: number; onChange: OnExpire }) {
  const { saved, error, retry } = useSetting(loadPowerHistory, onChange);
  if (error) return (
    <div className="flex flex-wrap items-center gap-3">
      <span role="alert" className="text-danger wrap-anywhere">{error}</span>
      <Button variant="secondary" onPress={retry}>重新加载</Button>
    </div>
  );
  if (!saved) return <Spinner className="mx-auto my-4" aria-label="正在加载开关机记录" />;
  if (!saved.length) return <p className="text-muted">暂无开关机记录</p>;
  return (
    <table>
      <thead><tr><th>开机时间</th><th>关机时间</th><th>运行时长</th></tr></thead>
      <tbody>
        {saved.map((cycle, i) => <CycleRow key={i} cycle={cycle} now={now} />)}
      </tbody>
    </table>
  );
}

export function PowerHistory({ routerTime, onChange }: { routerTime?: string; onChange: OnExpire }) {
  // 从日志读到路由器时间时开始计时, 包括打开记录弹窗前经过的时间.
  const clock = useRouterClock(routerTime);
  return (
    <Modal>
      <Button variant="secondary" size="sm"><Icon name="logs" />开关机记录</Button>
      <Modal.Backdrop>
        <Modal.Container placement="center" size="lg" scroll="inside">
          <Modal.Dialog className="power-history">
            <Modal.Header className="flex-row items-center justify-between">
              <Modal.Heading>开关机记录</Modal.Heading>
              <Button isIconOnly slot="close" variant="ghost" aria-label="关闭"><Icon name="close" /></Button>
            </Modal.Header>
            <Modal.Body className="text-foreground">
              <HistoryTable now={clock?.now} onChange={onChange} />
            </Modal.Body>
          </Modal.Dialog>
        </Modal.Container>
      </Modal.Backdrop>
    </Modal>
  );
}
