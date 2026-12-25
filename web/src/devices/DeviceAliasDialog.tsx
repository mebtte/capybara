import { Button, FieldError, Form, Input, Modal, Spinner, TextField } from "@heroui/react";
import { useState, type FormEvent } from "react";
import { deviceAliasError } from "../api/alias";
import { DeviceAliasChanged, saveDeviceAlias } from "../api/deviceAlias";
import type { Device } from "../api/devices";
import { message } from "../api/session";
import { DeviceLabel } from "./DeviceLabel";
import type { SessionExpired } from "./useDeviceList";

interface Props {
  device: Device;
  onClose: () => void;
  onChange: SessionExpired;
  onSaved: (mac: string, alias: string) => void;
}

export function DeviceAliasDialog({ device, onClose, onChange, onSaved }: Props) {
  const [draft, setDraft] = useState(device.alias ?? "");
  const [conflict, setConflict] = useState<DeviceAliasChanged>();
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState("");
  // 以打开弹窗时的设备快照为准. 冲突后保留草稿, 用最新别名供用户核对.
  const expectedAlias = conflict?.current.alias ?? device.alias ?? "";
  const invalid = deviceAliasError(draft);
  const disabled = !!invalid || draft.trim() === expectedAlias;

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (busy || disabled) return;
    setBusy(true);
    setFailure("");
    try {
      const result = await saveDeviceAlias({ mac: device.mac, alias: draft, expectedAlias });
      if (!result) return onChange(null);
      onSaved(result.mac, result.alias);
      onClose();
    } catch (cause) {
      if (cause instanceof DeviceAliasChanged) {
        setConflict(cause);
        onSaved(cause.current.mac, cause.current.alias);
      } else {
        setFailure(message(cause));
      }
      setBusy(false);
    }
  }

  return (
    <Modal.Backdrop isOpen isDismissable={!busy} isKeyboardDismissDisabled={busy}
      onOpenChange={open => { if (!open && !busy) onClose(); }}>
      <Modal.Container placement="center" size="md" scroll="inside">
        <Modal.Dialog>
          <Form onSubmit={submit}>
            <Modal.Header><Modal.Heading>{device.alias ? "修改设备别名" : "设置设备别名"}</Modal.Heading></Modal.Header>
            <Modal.Body className="flex flex-col gap-3">
              <div className="flex flex-col gap-1">
                <div>
                  {conflict && expectedAlias && <span className="text-sm text-muted">当前别名 </span>}
                  <DeviceLabel device={{ ...device, alias: expectedAlias }} />
                </div>
                {expectedAlias && device.hostname && expectedAlias !== device.hostname && (
                  <p className="text-sm text-muted wrap-anywhere">设备名 <bdi>{device.hostname}</bdi></p>
                )}
              </div>
              <TextField aria-label="设备别名" autoFocus fullWidth value={draft} isReadOnly={busy}
                isInvalid={!!invalid} onChange={value => { setDraft(value); setFailure(""); }}>
                <Input autoComplete="off" placeholder="例如 客厅电视" />
                {invalid ? <FieldError>{invalid}</FieldError> : (
                  <p className="text-xs text-muted">
                    别名仅在卡皮巴拉中显示. 留空保存后显示设备名. {[...draft.trim()].length}/64
                  </p>
                )}
              </TextField>
              {conflict && (
                <div className="flex flex-col gap-1 text-sm">
                  {!expectedAlias && <p>当前别名 <strong>未设置</strong></p>}
                  <p role="alert" className="text-danger">{message(conflict)}</p>
                </div>
              )}
              {failure && <p role="alert" className="text-sm text-danger">{failure}</p>}
            </Modal.Body>
            <Modal.Footer>
              <Button type="button" variant="secondary" isDisabled={busy} onPress={onClose}>取消</Button>
              <Button type="submit" isPending={busy} isDisabled={disabled}>
                {busy && <Spinner color="current" size="sm" />}{conflict ? "再次确认" : "保存"}
              </Button>
            </Modal.Footer>
          </Form>
        </Modal.Dialog>
      </Modal.Container>
    </Modal.Backdrop>
  );
}
