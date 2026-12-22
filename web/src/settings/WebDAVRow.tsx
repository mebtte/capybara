import { Button, Card, Spinner } from "@heroui/react";
import { useState } from "react";
import { loadWebDAV } from "../api/webdav";
import { Icon } from "../components/Icon";
import { useSetting } from "../hooks/useSetting";
import { WebDAVEditor } from "./WebDAVEditor";

export function WebDAVRow({ onChange }: { onChange: (session: null) => void }) {
  const { saved, error, retry, clear, apply } = useSetting(loadWebDAV, onChange);
  const [open, setOpen] = useState(false);
  return (
    <div className="system-row">
      <Card.Title><Icon name="cloud" />WebDAV</Card.Title>
      {saved ? (
        <>
          <p>{saved.address ? <bdi>{saved.address}</bdi> : <span className="text-muted">未配置</span>}</p>
          <Button variant="secondary" size="sm" aria-label={saved.address ? "编辑 WebDAV" : "配置 WebDAV"}
            onPress={() => setOpen(true)}>
            <Icon name={saved.address ? "edit" : "plus"} />{saved.address ? "编辑" : "配置"}
          </Button>
          {open && (
            <WebDAVEditor saved={saved} close={() => setOpen(false)} apply={apply}
              reload={() => { setOpen(false); clear(); retry(); }} />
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
