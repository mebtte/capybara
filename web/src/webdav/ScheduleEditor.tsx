import { Button, Input, Label, Modal, Spinner, TextField } from "@heroui/react";
import { useMemo, useState } from "react";
import type { SyncPlan, SyncStatus } from "../api/webdav";
import { Choice } from "../tasks/Choice";
import { dayOrder, minutes, newRule, pad, weekdays } from "../tasks/plans";
import { usePreview } from "../tasks/usePreview";
import { names, syncTime } from "./plan";
import type { Sync } from "./useSync";

const frequencies = { hour: "每小时", daily: "每天", week: "每周" };
const days = Object.fromEntries(dayOrder.map(day => ["d" + day, weekdays[day]]));

interface Props {
  sync: Sync;
  snapshot: SyncStatus;
  close: () => void;
}

export function ScheduleEditor({ sync, snapshot, close }: Props) {
  const { status, resource, label, locked, sending, loadError, error, onChange } = sync;
  const original = snapshot.plan;
  const [kind, setKind] = useState(original.kind);
  const [time, setTime] = useState(original.time);
  const [day, setDay] = useState(original.kind === "week" ? original.day : 1);
  const plan: SyncPlan = { kind, time: kind === "hour" ? "00:" + (time.slice(-2) || "00") : time, day: kind === "week" ? day : 0 };
  const dirty = plan.kind !== original.kind || plan.day !== original.day || plan.time !== original.time;
  const stale = status?.revision !== snapshot.revision || status.timezone !== snapshot.timezone;
  const disabled = stale || locked;
  // 预览由路由器的计划解析器计算. 页面只提交时分和星期, 由服务端生成受管计划.
  const rules = useMemo(() => [{ ...newRule(), kind, time: plan.time, days: [plan.day] }], [kind, plan.time, plan.day]);
  const preview = usePreview(rules, { time: Date.now() / 1000, timezone: snapshot.timezone }, onChange);
  const next = preview.next[0];

  return (
    <Modal.Backdrop isOpen isDismissable={!sending} isKeyboardDismissDisabled={!!sending}
      onOpenChange={open => { if (!open && !sending) close(); }}>
      <Modal.Container placement="center" size="md" scroll="inside">
        <Modal.Dialog>
          <Modal.Header><Modal.Heading>编辑{label}周期</Modal.Heading></Modal.Header>
          <Modal.Body className="flex flex-col gap-4 text-sm wrap-anywhere">
            <p className="flex flex-wrap justify-between gap-x-3 gap-y-1 text-muted">
              <span>{names[resource]}</span>
              <span>路由器时间 {preview.timezone || snapshot.timezone}</span>
            </p>
            <Choice label={label + "周期"} showLabel value={kind} options={frequencies} disabled={disabled}
              change={key => setKind(key as SyncPlan["kind"])} />
            {kind === "week" && (
              <Choice label="星期" showLabel value={"d" + day} options={days} disabled={disabled}
                change={key => setDay(Number(key.slice(1)))} />
            )}
            {kind === "hour" ? (
              <Choice label="执行分钟" showLabel value={String(Number(plan.time.slice(-2)))} options={minutes}
                disabled={disabled} change={key => setTime((time.slice(0, 3) || "00:") + pad(Number(key)))} />
            ) : (
              <TextField fullWidth isDisabled={disabled}>
                <Label>执行时间</Label>
                <Input type="time" step={60} value={time} onChange={event => setTime(event.target.value)} />
              </TextField>
            )}
            <div className="grid gap-2 text-muted" aria-live="polite">
              <p>{snapshot.enabled ? "本地修改后立即" + label + "." : "当前仅手动执行. 开启自动" + label + "后, 本地修改会立即" + label + "."}</p>
              {preview.error ? (
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <p role="alert" className="text-danger">{preview.error}</p>
                  {preview.retry && <Button size="sm" variant="secondary" onPress={preview.retry}>重试</Button>}
                </div>
              ) : preview.loading ? <p>正在核对计划...</p> : (
                <p>{snapshot.enabled ? "下次" + label : "开启后下次" + label} <span className="text-foreground">{syncTime(next, preview.timezone)}</span></p>
              )}
            </div>
            {(stale || loadError || error) && <p role="alert" className="text-danger">
              {stale ? "计划或时区已变化, 请关闭后重新核对." : loadError || error}
            </p>}
          </Modal.Body>
          <Modal.Footer>
            <Button variant="secondary" isDisabled={!!sending} onPress={close}>取消</Button>
            <Button isDisabled={disabled || !dirty || !!preview.error || preview.loading} isPending={!!sending} onPress={async () => {
              if (await sync.submit("schedule", snapshot, {}, plan)) close();
            }}>
              {sending && <Spinner size="sm" color="current" />}保存
            </Button>
          </Modal.Footer>
        </Modal.Dialog>
      </Modal.Container>
    </Modal.Backdrop>
  );
}
