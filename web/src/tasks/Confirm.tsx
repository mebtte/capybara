import { Button, Modal, Spinner } from "@heroui/react";
import { interpreters, type ScriptTask, type Summary, type TaskUpdate } from "../api/tasks";
import { describe } from "./plans";

export type Command = { action: "save"; task: TaskUpdate }
  | { action: "run"; task: ScriptTask }
  | { action: "delete"; task: Summary; backupRevision: string }
  | { action: "repair"; task: Summary }
  | { action: "discard" };

const actions = {
  save: ["保存任务", "确认保存"], run: ["立即运行", "确认运行"], delete: ["删除任务", "确认删除"],
  repair: ["启动并启用 cron", "确认启动"], discard: ["放弃修改", "放弃修改"],
};
interface Props {
  command: Command;
  busy: boolean;
  close: () => void;
  submit: () => void;
}

export function Confirm({ command, busy, close, submit }: Props) {
  const [heading, label] = actions[command.action];
  const plans = command.action === "save" ? command.task.plans.filter(plan => plan.enabled) : [];
  return (
    <Modal.Backdrop isOpen isDismissable={!busy} isKeyboardDismissDisabled={busy}
      onOpenChange={open => { if (!open && !busy) close(); }}>
      <Modal.Container placement="center" size="md" scroll="inside">
        <Modal.Dialog>
          <Modal.Header><Modal.Heading>{heading}</Modal.Heading></Modal.Header>
          <Modal.Body className="flex flex-col gap-3 wrap-anywhere">
            {command.action === "discard" && <p>返回任务列表将丢弃当前草稿.</p>}
            {command.action === "repair" && <p>启动 cron 并设置开机自启, 路由器上已启用的所有计划将恢复执行.</p>}
            {command.action === "delete" && <p>确认删除任务 "{command.task.name}" 及其{!command.task.action && "脚本, "}运行计划和全部历史记录?</p>}
            {command.action === "delete" && command.backupRevision && (
              <p className="text-sm text-danger">同时删除 WebDAV 中该任务的备份.</p>
            )}
            {(command.action === "save" || command.action === "run") && (
              <>
                <p className="font-medium">{command.task.name}</p>
                <p className="text-sm text-muted">
                  {command.task.action ? "预设 · 重启路由器" : interpreters[command.task.interpreter] + " · 超时 " + command.task.timeout + " 分钟"}
                </p>
                {command.action === "save" ? (
                  <>
                    {plans.length ? (
                      <>
                        <p>启用以下计划将启动 cron 并设置开机自启. 运行时间按 {command.task.timezone} 计算.</p>
                        <ul className="list-disc pl-5">{plans.map((plan, i) => <li key={i}>{describe(plan)}</li>)}</ul>
                      </>
                    ) : <p>保存后仅手动运行.</p>}
                  </>
                ) : <p>确认立即执行一次已保存的脚本?</p>}
                {command.task.action ? (
                  <p className="break-keep text-sm text-danger">重启期间网络会短暂中断. 系统忙时跳过本次重启.</p>
                ) : (
                  <>
                    <pre className="task-review">{command.task.code}</pre>
                    <p className="text-sm text-danger">脚本以 root 身份运行, 拥有路由器的完整系统权限.</p>
                  </>
                )}
              </>
            )}
          </Modal.Body>
          <Modal.Footer>
            <Button variant="secondary" isDisabled={busy} onPress={close}>取消</Button>
            <Button variant={["delete", "discard"].includes(command.action) ? "danger" : "primary"} isPending={busy} onPress={submit}>
              {busy && <Spinner size="sm" color="current" />}{label}
            </Button>
          </Modal.Footer>
        </Modal.Dialog>
      </Modal.Container>
    </Modal.Backdrop>
  );
}
