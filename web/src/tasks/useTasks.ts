import { useEffect, useEffectEvent, useRef, useState } from "react";
import { message, SessionError } from "../api/session";
import { loadTasks, taskRequest, type Snapshot, type Summary, type Task } from "../api/tasks";
import { useSetting } from "../hooks/useSetting";
import type { Command } from "./Confirm";
import { changed, edit, sameDefinition, type Draft } from "./draft";

function unknownResult(cause: unknown) {
  return !(cause instanceof SessionError) || [0, 408, 502, 504].includes(cause.status);
}

// 运行时轮询, 空闲时在下一次触发后刷新. 切到后台暂停请求.
function pollAfter({ tasks, time }: Snapshot) {
  if (tasks.some(t => t.last?.status === "running")) return 2000;
  const due = tasks.reduce((n, t) => Math.min(n, t.next[0] ?? Infinity), time + 59);
  return Math.max(2000, (due - time + 1) * 1000);
}

export function useTasks(onChange: (session: null) => void) {
  const [draft, setDraft] = useState<Draft>();
  const [command, ask] = useState<Command>();
  const [failure, setFailure] = useState("");
  const [busy, setBusy] = useState(false);
  const sending = useRef(false);
  const { saved, error, retry, apply } = useSetting(loadTasks, onChange, busy ? null : 0);
  const refreshVisible = useEffectEvent(() => { if (!document.hidden) retry(); });
  useEffect(() => {
    if (!saved || busy || error) return;
    const timer = setTimeout(refreshVisible, pollAfter(saved));
    document.addEventListener("visibilitychange", refreshVisible);
    return () => { clearTimeout(timer); document.removeEventListener("visibilitychange", refreshVisible); };
  }, [saved, error, busy]);

  function show(next?: Draft) {
    setFailure("");
    setDraft(next);
    window.scrollTo(0, 0);
  }

  function leave() {
    if (draft && changed(draft)) ask({ action: "discard" });
    else show();
  }

  // 详情已经包含最新版本. 在恢复轮询前同步列表, 避免新建任务短暂显示为已删除.
  function showTask(current: Task) {
    if (!saved) return;
    const tasks = [...saved.tasks];
    const index = tasks.findIndex(t => t.id === current.id);
    tasks[index < 0 ? tasks.length : index] = current;
    apply({ ...saved, timezone: current.timezone, tasks });
    show(edit(current.timezone, current));
  }

  // 列表仅有摘要. 运行前按版本加载完整脚本并展示给管理员核对.
  async function detail(task: Summary, run = false) {
    if (sending.current) return;
    sending.current = true;
    setBusy(true);
    setFailure("");
    try {
      const current = await taskRequest("detail", { id: task.id });
      if (!current) return onChange(null);
      if (current.id !== task.id || current.action !== task.action) throw new SessionError(412, "tasks");
      if (run) {
        if (current.action || current.revision !== task.revision) throw new SessionError(412, "tasks");
        ask({ action: "run", task: current });
      } else showTask(current);
    } catch (cause) {
      setFailure(message(cause));
      window.scrollTo(0, 0);
    } finally {
      sending.current = false;
      setBusy(false);
    }
  }

  async function submit() {
    if (!command || !saved || sending.current) return;
    if (command.action === "discard") {
      ask(undefined);
      return show();
    }
    sending.current = true;
    setFailure("");
    setBusy(true);
    let created = false;
    try {
      const { task } = command;
      if (command.action === "save") {
        const submitted = command.task;
        // 编辑时已有任务编号. 保存断连后只回读该任务, 逐项核对本次提交的内容和时区.
        const result = await taskRequest("save", submitted).catch(cause => {
          if (!submitted.id || !unknownResult(cause)) throw cause;
          return { id: submitted.id };
        });
        if (!result) return onChange(null);
        created = !submitted.id;
        const current = await taskRequest("detail", { id: result.id });
        if (!current) return onChange(null);
        if (current.id !== (submitted.id || result.id) || current.timezone !== submitted.timezone || !sameDefinition(current, submitted)) {
          throw new SessionError(412, "tasks");
        }
        showTask(current);
      } else {
        const target = { id: task.id, revision: task.revision };
        const result = command.action === "delete"
          ? await taskRequest("delete", { ...target, backupRevision: command.backupRevision })
          : await taskRequest(command.action, target);
        if (!result) return onChange(null);
        if (command.action === "delete") apply({ ...saved, tasks: saved.tasks.filter(t => t.id !== task.id) });
        if (result !== true) apply({ ...saved, tasks: saved.tasks.map(t => t.id === task.id ? { ...t, last: result } : t) });
      }
    } catch (cause) {
      const unknown = unknownResult(cause);
      if (created) show();
      setFailure(created ? "任务已保存, 请从任务列表重新加载详情."
        : unknown && command.action === "run" ? "脚本可能已经执行. 请核对最近运行记录后再决定是否重试."
        : unknown && command.action === "save" ? "保存结果待确认, 请先核对任务列表."
        : command.action === "delete" && cause instanceof SessionError && cause.status === 412
          ? "任务或 WebDAV 备份设置已变化, 请核对后重新确认." : message(cause));
      window.scrollTo(0, 0);
    } finally {
      // 恢复读取时刷新系统状态, 过期脚本和时区在编辑器中提示用户核对.
      ask(undefined);
      setBusy(false);
      sending.current = false;
    }
  }

  return { snapshot: saved, busy, error: error || failure, refresh: () => { setFailure(""); retry(); },
    draft, change: (next: Draft) => { setFailure(""); setDraft(next); }, show, leave, command, ask, detail, submit };
}
