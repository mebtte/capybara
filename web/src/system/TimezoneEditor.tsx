import { Button, Form, Modal, Spinner } from "@heroui/react";
import { useState, type FormEvent } from "react";
import { message, SessionError } from "../api/session";
import { loadTimezones, setTimezone, type Timezones } from "../api/timezone";
import { Icon } from "../components/Icon";
import { TimezonePicker } from "./TimezonePicker";

type Props = {
  saved: Timezones;
  apply: (value: Timezones | null) => void;
};

export function TimezoneEditor({ saved, apply }: Props) {
  const [open, setOpen] = useState(false);
  const [draft, setDraft] = useState(saved.current);
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState("");
  const [conflict, setConflict] = useState("");
  const [needsReload, setNeedsReload] = useState(false);
  const title = "编辑系统时区";
  const invalid = !saved.zones.includes(draft);
  const unchanged = draft === saved.current;

  function edit(value: string) {
    setDraft(value);
    setFailure("");
  }

  function changeOpen(next: boolean) {
    if (busy) return;
    if (next) {
      edit(saved.current);
      setConflict("");
      setNeedsReload(false);
    }
    setOpen(next);
  }

  // 冲突后只读取当前配置. 保留选择, 最新版本和设备时钟一起更新后再由用户确认.
  async function reload() {
    setBusy(true);
    setNeedsReload(true);
    setFailure("");
    try {
      apply(await loadTimezones());
      setNeedsReload(false);
    } catch (cause) {
      setFailure(message(cause));
    } finally {
      setBusy(false);
    }
  }

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (busy || needsReload || unchanged || invalid) return;
    setBusy(true);
    setFailure("");
    try {
      apply(await setTimezone(draft, saved.revision));
      setOpen(false);
    } catch (cause) {
      if (cause instanceof SessionError && cause.status === 412) {
        setConflict(message(cause));
        await reload();
      } else {
        setFailure(message(cause));
      }
    } finally {
      setBusy(false);
    }
  }

  return (
    <Modal isOpen={open} onOpenChange={changeOpen}>
      <Button variant="secondary" size="sm" aria-label={title}>
        <Icon name="edit" />编辑
      </Button>
      <Modal.Backdrop isDismissable={!busy} isKeyboardDismissDisabled={busy}>
        <Modal.Container placement="center" size="md">
          <Modal.Dialog>
            <Form onSubmit={submit}>
              <Modal.Header className="pb-2"><Modal.Heading>{title}</Modal.Heading></Modal.Header>
              <Modal.Body className="flex flex-col gap-2">
                {conflict && (
                  <div className="text-sm wrap-anywhere">
                    <p className="text-warning">{conflict}</p>
                    {!needsReload && <p>当前时区 {saved.current}</p>}
                  </div>
                )}
                <TimezonePicker zones={saved.zones} value={draft} busy={busy || needsReload} onChange={edit} />
                <p className="text-xs text-muted">定时任务将按新时区的本地时间执行.</p>
                {failure && <p className="text-danger wrap-anywhere">{failure}</p>}
              </Modal.Body>
              <Modal.Footer>
                <Button type="button" variant="secondary" isDisabled={busy} onPress={() => changeOpen(false)}>取消</Button>
                {needsReload ? (
                  <Button type="button" isPending={busy} onPress={reload}>重新加载</Button>
                ) : (
                  <Button type="submit" isPending={busy} isDisabled={unchanged || invalid}>
                    {busy && <Spinner size="sm" color="current" />}{conflict ? "确认保存" : "保存"}
                  </Button>
                )}
              </Modal.Footer>
            </Form>
          </Modal.Dialog>
        </Modal.Container>
      </Modal.Backdrop>
    </Modal>
  );
}
