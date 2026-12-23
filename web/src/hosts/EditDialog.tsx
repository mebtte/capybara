import { Button, Form, Modal, Spinner } from "@heroui/react";
import { useState, type FormEvent, type ReactNode } from "react";
import { message, SessionError } from "../api/session";

export interface EditorActions {
  onClose: () => void;
  onReload: () => Promise<void>;
}

interface Props extends EditorActions {
  title: string;
  deleting: boolean;
  disabled: boolean;
  changed: boolean;
  onSave: () => Promise<void>;
  children: (disabled: boolean) => ReactNode;
}

// 保留打开弹窗时的草稿. 并发修改后重新载入列表, 仅原条目未变时允许再次确认.
export function EditDialog({ title, deleting, disabled, changed, onClose, onReload, onSave, children }: Props) {
  const [busy, setBusy] = useState(false);
  const [stale, setStale] = useState(false);
  const [error, setError] = useState("");
  const locked = stale || changed || busy;
  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (locked || disabled) return;
    setBusy(true);
    setError("");
    try {
      await onSave();
      onClose();
    } catch (cause) {
      setStale(cause instanceof SessionError && cause.status === 412);
      setError(message(cause));
      setBusy(false);
    }
  }

  async function reload() {
    if (busy) return;
    setBusy(true);
    try {
      await onReload();
      setStale(false);
      setError("");
    } catch (cause) {
      setError(message(cause));
    } finally {
      setBusy(false);
    }
  }

  return (
    <Modal.Backdrop isOpen isDismissable={!busy} isKeyboardDismissDisabled={busy}
      onOpenChange={open => { if (!open && !busy) onClose(); }}>
      <Modal.Container placement="center" size="md" scroll="inside">
        <Modal.Dialog>
          <Form onSubmit={submit}>
            <Modal.Header><Modal.Heading>{title}</Modal.Heading></Modal.Header>
            <Modal.Body className="flex flex-col gap-4 wrap-anywhere text-sm">
              {changed ? <p role="alert" className="text-danger">原记录已被修改或删除, 请关闭后核对最新列表.</p> : children(locked)}
              {error && <p role="alert" className="text-danger">{error}</p>}
            </Modal.Body>
            <Modal.Footer>
              <Button type="button" variant="secondary" isDisabled={busy} onPress={onClose}>{changed ? "关闭" : "取消"}</Button>
              {stale ? (
                <Button type="button" onPress={reload} isPending={busy}>
                  {busy && <Spinner size="sm" color="current" />}重新加载
                </Button>
              ) : !changed && (
                <Button type="submit" variant={deleting ? "danger" : "primary"} isDisabled={disabled} isPending={busy}>
                  {busy && <Spinner size="sm" color="current" />}{deleting ? "确认删除" : "保存并应用"}
                </Button>
              )}
            </Modal.Footer>
          </Form>
        </Modal.Dialog>
      </Modal.Container>
    </Modal.Backdrop>
  );
}
