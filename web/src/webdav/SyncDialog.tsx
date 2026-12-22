import { Button, Modal, Radio, RadioGroup, Spinner } from "@heroui/react";
import { useState } from "react";
import type { SyncStatus, SyncCommand, SyncEntry } from "../api/webdav";
import { labels } from "../proxy/ruleRows";
import type { useSync } from "./useSync";

interface Props {
  sync: ReturnType<typeof useSync>;
  snapshot: SyncStatus;
  file: string;
  close: () => void;
}

function entry(rule?: SyncEntry) {
  if (!rule) return "已删除";
  if ("name" in rule) return <><bdi>{rule.name}</bdi> → <bdi>{rule.ip}</bdi></>;
  return <>{labels[rule.mode]} <bdi>{rule.value}</bdi>
    {rule.remark && <span dir="auto" className="block text-muted">{rule.remark}</span>}</>;
}

export function SyncDialog({ sync, snapshot, file, close }: Props) {
  const [choices, setChoices] = useState<SyncCommand["choices"]>({});
  const { sending, locked, error, status, submit } = sync;
  const { missing, conflicts = [] } = snapshot;
  const stale = snapshot.revision !== status?.revision;
  const disabled = locked || stale || (!missing && conflicts.some(c => !choices[c.id]));

  async function confirm() {
    // 逐条选择绑定打开时的快照, 由服务端在读取最新远端内容后再次核对.
    if (!disabled && await submit(missing ? "restore" : "resolve", snapshot, choices)) close();
  }
  return (
    <Modal.Backdrop isOpen isDismissable={!sending} isKeyboardDismissDisabled={!!sending}
      onOpenChange={open => { if (!open && !sending) close(); }}>
      <Modal.Container placement="center" size={missing ? "md" : "lg"} scroll="inside">
        <Modal.Dialog>
          <Modal.Header><Modal.Heading>{missing ? "恢复远端文件" : "处理同步冲突"}</Modal.Heading></Modal.Header>
          <Modal.Body className="flex flex-col gap-3 wrap-anywhere text-sm">
            {missing ? <p>确认使用本机当前记录在 WebDAV 目录重新创建 {file}?</p> : (
              <>
                <p className="text-muted">请为每处冲突选择要保留的记录. 其余更改将自动合并.</p>
                {conflicts.map(({ id, base, local, remote }, i) => (
                  <RadioGroup key={id} className="border-t border-separator pt-3" isDisabled={locked || stale}
                    aria-label={"冲突 " + (i + 1)} value={choices[id] ?? ""} onChange={value => {
                      if (value === "local" || value === "remote") setChoices({ ...choices, [id]: value });
                    }}>
                    <p className="text-muted">上次同步 · {base ? entry(base) : "尚无记录"}</p>
                    {(["local", "remote"] as const).map(side => (
                      <Radio key={side} value={side}>
                        <Radio.Content className="min-h-10 w-full items-start py-2.5">
                          <Radio.Control className="mt-0.5"><Radio.Indicator /></Radio.Control>
                          <span className="min-w-0">{side === "local" ? "本地" : "远端"} · {entry(side === "local" ? local : remote)}</span>
                        </Radio.Content>
                      </Radio>
                    ))}
                  </RadioGroup>
                ))}
              </>
            )}
            {(stale || sync.loadError || error) && (
              <p role="alert" className="text-danger">{stale ? "同步状态已变化, 请关闭后核对最新记录." : sync.loadError || error}</p>
            )}
          </Modal.Body>
          <Modal.Footer>
            <Button variant="secondary" isDisabled={!!sending} onPress={close}>取消</Button>
            <Button isPending={!!sending} isDisabled={disabled} onPress={confirm}>
              {sending && <Spinner size="sm" color="current" />}{missing ? "确认恢复" : "确认同步"}
            </Button>
          </Modal.Footer>
        </Modal.Dialog>
      </Modal.Container>
    </Modal.Backdrop>
  );
}
