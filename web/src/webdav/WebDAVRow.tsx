import { Button, Card, Spinner } from "@heroui/react";
import { useState } from "react";
import type { WebDAVSettings } from "../api/webdav";
import { Icon } from "../components/Icon";
import type { useSetting } from "../hooks/useSetting";
import { WebDAVEditor } from "./WebDAVEditor";

export type Connection = ReturnType<typeof useSetting<WebDAVSettings>>;

export function WebDAVRow({ connection }: { connection: Connection }) {
  const { saved, error, retry, clear, apply } = connection;
  // 后台发现连接已被其它客户端更换时, 弹窗继续核对打开时的目录和版本.
  const [dialog, setDialog] = useState<{ snapshot: WebDAVSettings; clearing: boolean }>();
  return (
    <div className="system-row">
      <Card.Title><Icon name="cloud" />WebDAV</Card.Title>
      {saved ? (
        <>
          <p>{saved.address ? <bdi>{saved.address}</bdi> : <span className="text-muted">未配置</span>}</p>
          <div className="flex items-center gap-2 max-[681px]:row-start-1 max-[681px]:col-start-2 max-[360px]:[&>button]:px-2">
            <Button variant="secondary" size="sm" aria-label={saved.address ? "编辑 WebDAV" : "配置 WebDAV"}
              onPress={() => setDialog({ snapshot: saved, clearing: false })}>
              <Icon name={saved.address ? "edit" : "plus"} />{saved.address ? "编辑" : "配置"}
            </Button>
            {saved.address && (
              <Button variant="danger-soft" size="sm" aria-label="清除 WebDAV 配置"
                onPress={() => setDialog({ snapshot: saved, clearing: true })}>
                <Icon name="trash" />清除配置
              </Button>
            )}
          </div>
          {dialog && (
            <WebDAVEditor saved={dialog.snapshot} changed={dialog.snapshot.revision !== saved.revision}
              clearing={dialog.clearing} close={() => setDialog(undefined)} apply={apply}
              reload={() => { setDialog(undefined); clear(); retry(); }} />
          )}
        </>
      ) : error ? (
        <>
          <p role="alert" className="text-danger">{error}</p>
          <Button variant="secondary" size="sm" onPress={retry}>重新加载</Button>
        </>
      ) : <Spinner size="sm" aria-label="正在读取 WebDAV 配置" />}
    </div>
  );
}
