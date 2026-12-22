import { Button, Modal, Spinner } from "@heroui/react";
import { useEffect, useRef, useState } from "react";
import { rebootNow } from "../api/reboot";
import { currentSession, message, SessionError } from "../api/session";
import type { Target } from "../api/tasks";
import { Icon } from "../components/Icon";

type Phase = "confirm" | "sending" | "waiting" | "unknown" | "changed";
interface Props {
  task?: Target & { name: string };
  isDisabled?: boolean;
  size?: "sm";
  onStale?: () => void;
  onChange: (session: null) => void;
}

export function RebootNow({ task, isDisabled, size, onStale, onChange }: Props) {
  const [open, setOpen] = useState(false);
  const [target, setTarget] = useState<Props["task"]>();
  const [phase, setPhase] = useState<Phase>("confirm");
  const [error, setError] = useState("");
  const started = useRef<number | null>(null);
  const busy = phase === "sending" || phase === "waiting";

  async function confirm() {
    if (started.current !== null) return;
    started.current = performance.now();
    setPhase("sending");
    setError("");
    try {
      if (await rebootNow(target) === null) return onChange(null);
      setPhase("waiting");
    } catch (cause) {
      // 重启可能先于 HTTP 回包断开连接. 只在收到明确拒绝时允许重新确认.
      if (cause instanceof SessionError) {
        started.current = null;
        setError(message(cause));
        setPhase(cause.status === 412 ? "changed" : "confirm");
        if (cause.status === 412) onStale?.();
      } else {
        setPhase("waiting");
      }
    }
  }

  useEffect(() => {
    if (phase !== "waiting") return;
    const controller = new AbortController();
    let timer: ReturnType<typeof setTimeout>;
    async function check() {
      try {
        const signal = AbortSignal.any([controller.signal, AbortSignal.timeout(4000)]);
        const session = await currentSession(signal);
        if (signal.aborted) return;
        if (!session) return onChange(null);
        // 新内核的运行时间应短于发出请求后的经过时间. 旧服务仍在线时继续等待.
        const uptime = session.system.uptime;
        if (started.current !== null && uptime * 1000 <= performance.now() - started.current) {
          location.reload();
          return;
        }
      } catch {
        // 期间网络会短暂中断, 等待下一轮只读查询.
      }
      if (!controller.signal.aborted) timer = setTimeout(check, 4000);
    }
    timer = setTimeout(check, 4000);
    const timeout = setTimeout(() => setPhase("unknown"), 120_000);
    return () => {
      controller.abort();
      clearTimeout(timer);
      clearTimeout(timeout);
    };
  }, [phase, onChange]);

  function changeOpen(next: boolean) {
    if (busy) return;
    if (next) {
      // 弹窗始终绑定打开时的版本, 列表轮询可以继续刷新.
      setTarget(task);
      setPhase("confirm");
      started.current = null;
      setError("");
    }
    setOpen(next);
  }

  return (
    <Modal isOpen={open} onOpenChange={changeOpen}>
      <Button variant="danger-soft" className="reboot-now" size={size} isDisabled={isDisabled}
        aria-label={task ? "立即重启 " + task.name : undefined}><Icon name="power" />立即重启</Button>
      <Modal.Backdrop isDismissable={!busy} isKeyboardDismissDisabled={busy}>
        <Modal.Container size="md" placement="center">
          <Modal.Dialog>
            <Modal.Header><Modal.Heading>{busy ? "正在重启路由器" : "立即重启"}</Modal.Heading></Modal.Header>
            <Modal.Body className="wrap-anywhere">
              {target && <p className="font-medium">{target.name}</p>}
              {phase === "changed" ? null : phase === "confirm" ? <p>确认立即重启路由器? 所有 WiFi 和有线设备会短暂断网.</p>
                : phase === "unknown" ? <p>暂时无法确认重启结果, 请检查路由器连接后刷新页面.</p>
                : <p>正在等待路由器恢复连接, 恢复后页面会自动刷新.</p>}
              {error && <p className="text-danger">{error}</p>}
            </Modal.Body>
            <Modal.Footer>
              {phase === "unknown" || phase === "changed" ? (
                <Button variant="secondary" onPress={() => changeOpen(false)}>关闭</Button>
              ) : busy ? <Spinner size="sm" /> : (
                <>
                  <Button variant="secondary" onPress={() => changeOpen(false)}>取消</Button>
                  <Button variant="danger" onPress={confirm}>确认重启</Button>
                </>
              )}
            </Modal.Footer>
          </Modal.Dialog>
        </Modal.Container>
      </Modal.Backdrop>
    </Modal>
  );
}
