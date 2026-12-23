import { Button, Modal, Spinner } from "@heroui/react";
import { useRef, useState } from "react";
import { message, SessionError } from "../../api/session";
import { loadRemoteTasks, restoreTask, type RemoteTask } from "../../api/taskBackup";
import { interpreters, type Snapshot } from "../../api/tasks";
import { useSetting } from "../../hooks/useSetting";
import { describe } from "../plans";
import { RemoteList } from "./RemoteList";

interface Props {
  snapshot: Snapshot;
  onChange: (session: null) => void;
  refresh: () => void;
  close: () => void;
}

function reviewIssue(task: RemoteTask, snapshot: Snapshot) {
  if (task.action !== undefined) return task.action === "reboot" ? "" : "当前版本暂不支持此预置任务.";
  return snapshot.interpreters.includes(task.interpreter) ? "" : "本机缺少解释器 " + interpreters[task.interpreter] + ".";
}

export function RemoteDialog({ snapshot, onChange, refresh, close }: Props) {
  const { saved, error, clear, retry, apply } = useSetting(loadRemoteTasks, onChange, 0, 60_000);
  const [review, setReview] = useState<{ task: RemoteTask; timezone: string }>();
  const [failure, setFailure] = useState("");
  const [notice, setNotice] = useState("");
  const [busy, setBusy] = useState(false);
  const sending = useRef(false);
  const task = review?.task;
  const issue = task && reviewIssue(task, snapshot);
  const stale = review && review.timezone !== snapshot.timezone;

  function reload() {
    clear();
    retry();
    refresh();
    setReview(undefined);
  }

  async function restore() {
    if (!saved || !review || !task || task.local || issue || stale || sending.current) return;
    sending.current = true;
    setBusy(true);
    setFailure("");
    try {
      const result = await restoreTask(task, review.timezone);
      if (!result) return onChange(null);
      apply({ tasks: saved.tasks.map(item => item.id === result.id ? { ...item, local: true } : item) });
      setNotice('已恢复 "' + task.name + '", 仅可手动运行.');
      setReview(undefined);
      refresh();
    } catch (cause) {
      // 过期和断线都先回读两端, 由用户再次打开详情核对, 避免重放恢复请求.
      if (cause instanceof SessionError && cause.status === 412) {
        setFailure("任务或路由器时区已变化, 请重新核对.");
        reload();
      } else if (!(cause instanceof SessionError) || [0, 408, 502, 504].includes(cause.status)) {
        setFailure("恢复结果待确认, 请先核对最新任务列表.");
        reload();
      } else setFailure(message(cause));
    } finally {
      sending.current = false;
      setBusy(false);
    }
  }

  return (
    <Modal.Backdrop isOpen isDismissable={!busy} isKeyboardDismissDisabled={busy}
      onOpenChange={open => { if (!open && !busy) close(); }}>
      <Modal.Container placement="center" size="lg" scroll="inside">
        <Modal.Dialog key={task?.id ?? "list"}>
          <Modal.Header><Modal.Heading>{!task ? "远程任务" : task.local ? "查看远程任务" : "核对远程任务"}</Modal.Heading></Modal.Header>
          <Modal.Body className="flex flex-col gap-3 text-sm wrap-anywhere">
            {notice && <p role="status" className="text-accent">{notice}</p>}
            {(error || failure) && <p role="alert" className="text-danger">{error || failure}</p>}
            {review && task ? (
              <>
                <bdi className="font-medium">{task.name}</bdi>
                {task.action === undefined ? (
                  <>
                    <p className="text-muted">{interpreters[task.interpreter]} · 超时 {task.timeout} 分钟</p>
                    <pre className="task-review" dir="ltr">{task.code}</pre>
                    <p className="text-danger">脚本以 root 身份运行, 拥有路由器的完整系统权限.</p>
                  </>
                ) : <p>预设 · {task.action === "reboot" ? "重启路由器" : task.action}</p>}
                {task.plans.length ? (
                  <div>
                    <p className="text-muted">运行计划 · {review.timezone}</p>
                    <ul className="list-disc pl-5">{task.plans.map((plan, i) =>
                      <li key={i}>{describe({ ...plan, enabled: false })}</li>)}</ul>
                  </div>
                ) : <p className="text-muted">仅手动运行</p>}
                {issue && <p role="alert" className="text-danger">{issue}</p>}
                {task.local ? <p className="text-muted">本地已存在相同 ID 的任务.</p> : !issue &&
                  <p className="task-warning">恢复后所有运行计划均为关闭状态. 请在本机核对后按需启用.</p>}
                {stale && <p role="alert" className="text-danger">路由器时区已变化, 请重新加载后核对.</p>}
              </>
            ) : saved ? (
              <RemoteList tasks={saved.tasks} review={task => {
                setFailure("");
                setNotice("");
                setReview({ task, timezone: snapshot.timezone });
              }} />
            ) : !error && <Spinner size="sm" className="mx-auto" aria-label="正在读取远程任务" />}
          </Modal.Body>
          <Modal.Footer>
            <Button variant="secondary" isDisabled={busy} onPress={() => {
              if (!task) return close();
              setReview(undefined);
              setFailure("");
            }}>{task ? "返回列表" : "关闭"}</Button>
            {error || stale ? <Button onPress={reload}>重新加载</Button>
              : task && !task.local && !issue && <Button isPending={busy} onPress={restore}>
                {busy && <Spinner size="sm" color="current" />}确认恢复
              </Button>}
          </Modal.Footer>
        </Modal.Dialog>
      </Modal.Container>
    </Modal.Backdrop>
  );
}
