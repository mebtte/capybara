import { useCallback, useEffect, useRef, useState } from "react";
import { message, SessionError } from "../api/session";
import type { UpdateCommand, UpdateStatus } from "../api/update";
import { followUpdate } from "./followUpdate";

export function useUpdate(onChange: (session: null) => void, reloadOutlet: () => void) {
  const [status, setStatus] = useState<UpdateStatus>();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");
  const task = useRef<AbortController | null>(null);
  const run = useCallback(async (command?: UpdateCommand) => {
    if (task.current) return;
    const controller = new AbortController();
    task.current = controller;
    setBusy(true);
    setError("");
    setNotice("");
    try {
      const result = await followUpdate(command, controller.signal, status => {
        setStatus(status);
        if (command && status.reason === "proxy") reloadOutlet();
      }).catch(cause => {
        if (controller.signal.aborted || !command || !(cause instanceof SessionError) || ![409, 424].includes(cause.status)) throw cause;
        // 另一端可能更换了更新出口. 同时回读版本与出口, 等待用户核对后再次操作.
        setNotice(message(cause));
        reloadOutlet();
        return followUpdate(undefined, controller.signal, latest => {
          setStatus(latest);
          // 另一端可能刚检查到超出升级范围的版本. 优先展示本机与目标版本的兼容性提示.
          if (latest.reason === "incompatible") setNotice("");
        });
      });
      if (controller.signal.aborted) return;
      if (result === "expired") return onChange(null);
      if (result === "updated") return location.reload();
      if (result === "previous") setError("服务仍在运行旧版本, 请检查系统日志后重试");
      if (result === "timeout") setError("暂时无法确认更新结果, 请检查连接并刷新页面");
    } catch (cause) {
      if (!controller.signal.aborted) setError(message(cause));
    } finally {
      if (task.current === controller) {
        task.current = null;
        setBusy(false);
      }
    }
  }, [onChange, reloadOutlet]);

  // 返回设置页时接续后台任务. 首次读取仅查询路由器已有状态.
  useEffect(() => {
    void run();
    return () => {
      task.current?.abort();
      task.current = null;
    };
  }, [run]);

  return { status, busy, notice, error, run };
}
