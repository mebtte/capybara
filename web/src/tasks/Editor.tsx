import { Button, Card, Input, Label, TextField } from "@heroui/react";
import type { ScriptTask, Snapshot } from "../api/tasks";
import { Icon } from "../components/Icon";
import { RebootNow } from "../reboot/RebootNow";
import { Conflict, type ConflictProps } from "./Conflict";
import { changed, problem, type Fields } from "./draft";
import { PlanEditor } from "./PlanEditor";
import { ScriptFields } from "./ScriptFields";
import { usePreview } from "./usePreview";

interface Props extends Omit<ConflictProps, "latest" | "timezone"> {
  snapshot: Snapshot;
  refresh: () => void;
  save: () => void;
  run: (task: ScriptTask) => void;
  cancel: () => void;
  busy: boolean;
}

export function Editor({ draft, snapshot, onChange, refresh, change, save, run, cancel, busy }: Props) {
  const { fields, base } = draft;
  const latest = base ? snapshot.tasks.find(t => t.id === base.id) : undefined;
  const stale = snapshot.timezone !== draft.timezone || latest?.revision !== base?.revision;
  const dirty = changed(draft);
  const invalid = problem(fields, snapshot, latest);
  const missing = fields.action ? latest?.missingAction : !snapshot.interpreters.includes(fields.interpreter);
  const preview = usePreview(fields.plans, snapshot, onChange);
  const running = latest?.last?.status === "running";
  const runDisabled = busy || stale || dirty || running || missing || !!invalid;
  function update(fields: Fields) {
    change({ ...draft, fields });
  }

  return (
    <>
      {stale && (
        <Conflict key={snapshot.timezone + latest?.revision} draft={draft} latest={latest}
          timezone={snapshot.timezone} change={change} onChange={onChange} />
      )}
      <div className="task-editor">
        <Card className="task-script">
          <Card.Header className="task-row">
            <Card.Title>
              <Icon name={fields.action ? "power" : "terminal"} />{fields.action ? "重启路由器" : "任务脚本"}
            </Card.Title>
            <span className="text-muted" role="status">{dirty ? "待保存" : base ? "已保存" : "新建任务"}</span>
          </Card.Header>
          <TextField fullWidth value={fields.name} onChange={name => update({ ...fields, name })}>
            <Label>任务名称</Label>
            <Input autoComplete="off" placeholder={fields.action ? "例如 周末重启" : "例如 磁盘空间检查"} />
          </TextField>
          {fields.action ? (
            <>
              <p className="task-warning break-keep">重启期间网络会短暂中断. 系统忙时跳过本次重启.</p>
              {missing && !invalid && <p className="text-danger">缺少 ubus, 请检查路由器上的 /bin/ubus.</p>}
            </>
          ) : <ScriptFields fields={fields} available={snapshot.interpreters} change={update} />}
          {(base || dirty) && invalid && <p role="alert" className="text-danger">{invalid}</p>}
        </Card>
        <PlanEditor rules={fields.plans} patch={plans => update({ ...fields, plans })} snapshot={snapshot} preview={preview} />
        <div className="task-actions task-footer">
          {base && (base.action ? (
            <div className="mr-auto"><RebootNow task={base} isDisabled={runDisabled} onChange={onChange} onStale={refresh} /></div>
          ) : (
            <Button variant="secondary" className="mr-auto" onPress={() => run(base)} isDisabled={runDisabled}>
              <Icon name="play" />{running ? "运行中" : "立即运行"}
            </Button>
          ))}
          {(!base || dirty) && (
            <Button variant="ghost" isDisabled={busy || stale}
              onPress={() => base ? change({ ...draft, fields: draft.initial }) : cancel()}>{base ? "还原" : "取消"}</Button>
          )}
          <Button isDisabled={busy || stale || (!!base && !dirty) || !!invalid || !!preview.error || preview.loading}
            onPress={save}>保存任务</Button>
        </div>
      </div>
    </>
  );
}
