import { Button, Card, Spinner } from "@heroui/react";
import { useEffect, useState } from "react";
import { loadWebDAV } from "../api/webdav";
import { Icon } from "../components/Icon";
import { useSetting } from "../hooks/useSetting";
import { SyncRow } from "./SyncRow";
import { useSync } from "./useSync";
import { WebDAVRow, type Connection } from "./WebDAVRow";

function selectedTask() {
  return new URLSearchParams(location.hash.split("?")[1]).get("task");
}

function useTarget() {
  const [target, setTarget] = useState(selectedTask);
  useEffect(() => {
    const select = () => setTarget(selectedTask());
    window.addEventListener("hashchange", select);
    return () => window.removeEventListener("hashchange", select);
  }, []);
  return target;
}

type Props = { onChange: (session: null) => void };

function SyncJobs({ onChange, target, connection }: Props & { target: string | null; connection: Connection }) {
  const { saved, error, retry } = connection;
  const shared = { revision: saved?.revision ?? "", busy: !saved && !error, onChange };
  const rules = useSync({ ...shared, resource: "rules" });
  const outlets = useSync({ ...shared, resource: "outlets" });
  const hosts = useSync({ ...shared, resource: "hosts" });
  const feeds = useSync({ ...shared, resource: "subscriptions" });
  const tasks = useSync({ ...shared, resource: "tasks" });
  const syncJobs = [rules, outlets, hosts, feeds];
  const jobs = [...syncJobs, tasks];
  const ready = jobs.every(job => job.status || job.loadError);
  const timezone = jobs.find(job => job.status?.timezone)?.status?.timezone;
  // 只有连接版本不一致才补读 WebDAV. 普通的计划调整, 冲突和执行结果由各任务独立刷新.
  const changed = saved && jobs.some(({ status }) => status?.connectionRevision && status.connectionRevision !== saved.revision);
  useEffect(() => {
    if (changed) retry();
  }, [changed, retry]);
  // 等任务高度确定后再定位. 导航保留原始页面地址, 支持浏览器返回.
  useEffect(() => {
    if (target === "webdav") window.scrollTo({ top: 0 });
    else if (target && ready) document.getElementById("sync-" + target)?.scrollIntoView({ block: "center" });
  }, [target, ready]);

  if (changed) return (
    <Card className="flex flex-row flex-wrap items-center gap-3 text-sm">
      {error ? <>
        <p role="alert" className="text-danger">{error}</p>
        <Button size="sm" variant="secondary" onPress={retry}>重新加载</Button>
      </> : <><Spinner size="sm" />正在重新读取 WebDAV 连接...</>}
    </Card>
  );

  return (
    <>
      <Card className="sync-jobs">
        <Card.Header className="flex flex-row flex-wrap items-center justify-between gap-2">
          <Card.Title><Icon name="refresh" />同步任务</Card.Title>
          {timezone && <span className="text-muted">路由器时间 {timezone}</span>}
        </Card.Header>
        <p className="text-muted">开启自动同步后, 本地修改立即同步, 路由器定时检查远端更改.</p>
        {syncJobs.map(job => <SyncRow key={job.resource} sync={job} active={target === job.resource} />)}
      </Card>
      <Card className="sync-jobs">
        <Card.Title><Icon name="upload" />备份任务</Card.Title>
        <p className="text-muted">开启自动备份后, 任务变更立即备份, 删除本机任务时同时删除对应备份. 脚本以明文保存.</p>
        <SyncRow sync={tasks} active={target === "tasks"} />
      </Card>
    </>
  );
}

export default function SyncPage({ onChange }: Props) {
  const connection = useSetting(loadWebDAV, onChange);
  const target = useTarget();
  return (
    <div className="system-stack">
      <Card id="sync-webdav" data-active={target === "webdav"} className="system-settings">
        <WebDAVRow connection={connection} />
      </Card>
      {/* 切换连接时立即移除旧目录的状态和冲突详情, 再按新版本读取全部任务. */}
      <SyncJobs key={connection.saved?.revision} connection={connection} target={target} onChange={onChange} />
    </div>
  );
}
