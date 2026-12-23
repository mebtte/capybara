import { Button, Card, Modal, Spinner } from "@heroui/react";
import { useState } from "react";
import { updateError, type UpdateStatus } from "../api/update";
import { Icon } from "../components/Icon";
import { UpdateOutlet } from "../proxy/UpdateOutlet";
import { useProxy } from "../proxy/useProxy";
import { useUpdate } from "./useUpdate";

function Progress({ status }: { status: UpdateStatus }) {
  const { state, supported, size, downloaded, latest } = status;
  if (state === "idle") return null;
  if (state === "checking") return "正在检查 GitHub 发布版本...";
  if (state === "latest") return "已是最新版本";
  if (state === "downloading") {
    const progress = size ? Math.floor((downloaded ?? 0) * 100 / size) : undefined;
    return <>
      正在下载 {latest} {progress !== undefined && `· ${progress}%`}
      <progress className="block mt-1 w-full h-2 accent-accent" aria-label="下载进度" value={progress} max={100} />
    </>;
  }
  if (state === "restarting") return "正在重启卡皮巴拉服务, 新版本启动后自动刷新";
  return <>
    {state === "ready" ? "已下载并校验" : "可更新至"} {latest}
    {size && ` · ${(size / 1024 / 1024).toFixed(1)} MiB`} · {" "}
    <a className="whitespace-nowrap text-accent underline" href={`https://github.com/mebtte/capybara/releases/tag/${latest}`}
      target="_blank" rel="noreferrer">发布说明</a>
    {!supported && <><br />在线更新需要安装在 /usr/bin/capybara 的 Linux ARM64 程序.</>}
  </>;
}

function Restart({ version, onConfirm }: { version: string; onConfirm: () => void }) {
  const [open, setOpen] = useState(false);
  return (
    <Modal isOpen={open} onOpenChange={setOpen}>
      <Button size="sm"><Icon name="refresh" />重启更新</Button>
      <Modal.Backdrop>
        <Modal.Container placement="center" size="md">
          <Modal.Dialog>
            <Modal.Header><Modal.Heading>重启卡皮巴拉服务</Modal.Heading></Modal.Header>
            <Modal.Body>确认安装 {version} 并重启卡皮巴拉服务? 管理页面会短暂断开, 新版本启动后自动刷新.</Modal.Body>
            <Modal.Footer>
              <Button variant="secondary" onPress={() => setOpen(false)}>取消</Button>
              <Button onPress={onConfirm}>确认更新并重启</Button>
            </Modal.Footer>
          </Modal.Dialog>
        </Modal.Container>
      </Modal.Backdrop>
    </Modal>
  );
}

function Action({ status, busy, error, run, target }: ReturnType<typeof useUpdate> & { target?: string }) {
  if (error) return <Button variant="secondary" size="sm" onPress={() => run()}>重新加载</Button>;
  if (!status || busy) return <Spinner size="sm" aria-label="正在获取更新状态" className="justify-self-end" />;
  const version = status.latest;
  if (version && status.supported && (status.state === "ready" || status.state === "available")) {
    const ready = status.state === "ready";
    return (
      <div className="update-actions">
        <Button size="sm" variant="secondary" onPress={() => run({ action: "check", target })}>
          {ready ? "清除并重新检查" : "重新检查"}
        </Button>
        {ready ? <Restart version={version} onConfirm={() => run({ action: "restart", version })} /> : (
          <Button size="sm" onPress={() => run({ action: "download", version, target })}><Icon name="download" />下载更新</Button>
        )}
      </div>
    );
  }
  return (
    <Button size="sm" variant="secondary" onPress={() => run({ action: "check", target })}>
      <Icon name="refresh" />{status.state === "failed" ? "重新检查" : "检查更新"}
    </Button>
  );
}

export function UpdateRow({ onChange }: { onChange: (session: null) => void }) {
  const { panel, error: outletError, reset } = useProxy(onChange, 0);
  const update = useUpdate(onChange, reset);
  const { status, error, notice } = update;
  // 以路由器实际运行的版本为准, 兼容旧服务返回的已下载状态.
  const development = status?.current === "";
  const failure = error || notice || (status && updateError(status));
  return (
    <div className="system-row">
      <Card.Title><Icon name="refresh" />版本更新</Card.Title>
      <p role="status" className="flex flex-col gap-1">
        {status && (status.current || "开发版")}
        {development && <span className="text-muted">在线更新仅适用于正式版</span>}
        {!error && status && !development && status.state !== "idle" && status.state !== "failed" && (
          <span className="text-muted"><Progress status={status} /></span>
        )}
        {failure && <span role="alert" className="text-danger">{failure}</span>}
      </p>
      {!development && <Action {...update} busy={update.busy || (!panel && !outletError)} target={panel?.state.programUpdateTarget} />}
      {(panel?.state.programUpdateRevision || outletError) && (
        <div className="program-outlet">
          {panel && <UpdateOutlet panel={panel} purpose="program" disabled={update.busy} />}
          {outletError && (
            <div className="proxy-line justify-between">
              <span className="flex-1 text-danger" role="alert">{!panel && "读取更新出口失败. "}{outletError}</span>
              <Button size="sm" variant="secondary" onPress={reset}>重新加载出口</Button>
            </div>
          )}
        </div>
      )}
    </div>
  );
}
