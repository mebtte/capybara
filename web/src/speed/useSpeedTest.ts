import { useEffect, useRef, useState } from "react";
import { runSpeedTest, type BandwidthSample, type SpeedProgress } from "../api/speed";

const initial: SpeedProgress = {
  phase: "latency", progress: 0, latency: null, jitter: null, download: null, upload: null,
};
type State = "idle" | "running" | "stopped" | "done" | "failed";

export function useSpeedTest(onChange: (session: null) => void) {
  const [state, setState] = useState<State>("idle");
  const [current, setCurrent] = useState(initial);
  const [samples, setSamples] = useState<BandwidthSample[]>([]);
  const [seconds, setSeconds] = useState(0);
  const [error, setError] = useState("");
  const task = useRef<AbortController | null>(null);

  useEffect(() => () => task.current?.abort(), []);

  function stop() {
    task.current?.abort();
    task.current = null;
    setState("stopped");
  }

  async function start() {
    if (task.current) return;
    const controller = new AbortController();
    task.current = controller;
    setState("running");
    setError("");
    setCurrent(initial);
    setSamples([]);
    const began = performance.now();
    try {
      // 取消后用户可以立即重测. 上一次任务的延迟回包只属于它自己的控制器.
      const result = await runSpeedTest(controller.signal, (next, point) => {
        if (controller.signal.aborted) return;
        setCurrent(next);
        if (point) setSamples(previous => [...previous, point]);
      });
      if (controller.signal.aborted) return;
      if (!result) return onChange(null);
      setCurrent(result);
      setSeconds((performance.now() - began) / 1000);
      setState("done");
    } catch (cause) {
      if (controller.signal.aborted) return;
      setState("failed");
      setError(cause instanceof Error ? cause.message : "测速失败, 请重试");
    } finally {
      if (task.current === controller) task.current = null;
    }
  }

  return { state, current, samples, seconds, error, start, stop };
}
