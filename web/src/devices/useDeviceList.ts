import { useEffect, useRef, useState } from "react";
import { loadDeviceBlocks, type DeviceBlocks } from "../api/deviceBlocks";
import { deviceName, loadDevices, type Device, type DeviceScope, type DeviceSnapshot } from "../api/devices";
import { message } from "../api/session";
import { useSetting } from "../hooks/useSetting";

export type SessionExpired = (session: null) => void;
export type DeviceList = ReturnType<typeof useDeviceList>;

export function useDeviceList(active: boolean, onChange: SessionExpired) {
  const [snapshot, setSnapshot] = useState<DeviceSnapshot>();
  const [scope, setScope] = useState<DeviceScope>("traffic");
  const [offlineOpen, setOfflineOpen] = useState(false);
  const [error, setError] = useState("");
  const [updated, setUpdated] = useState<Date>();
  const [busy, setBusy] = useState(false);
  const [attempt, setAttempt] = useState(0);
  const pending = useRef<AbortController | undefined>(undefined);
  const [blockTarget, setBlockTarget] = useState<Device | "list">();
  const [blockNames, setBlockNames] = useState(new Map<string, string>());
  const blocks = useSetting(loadDeviceBlocks, onChange, active ? 0 : null);

  function isBlocked(device: Device) {
    return device.blocked ?? blocks.saved?.has(device.mac) ?? false;
  }

  // 名单独立于在线设备. 每次打开弹窗都重新读取, 保存时只核对目标 MAC.
  function showBlocks(target: Device | "list") {
    blocks.clear();
    blocks.retry();
    setBlockTarget(target);
  }

  // 拉黑可能使设备立即离线. 名单里暂时找不到设备行时沿用确认时的显示名.
  function rememberBlocked(device: Device) {
    setBlockNames(names => new Map(names).set(device.mac, deviceName(device, "")));
  }

  useEffect(() => {
    if (!active) {
      setOfflineOpen(false);
      setBlockTarget(undefined);
      setBlockNames(new Map());
      blocks.clear();
      setSnapshot(undefined);
      setScope("traffic");
      setError("");
      setUpdated(undefined);
      return;
    }
    let timer: ReturnType<typeof setTimeout>;
    let feedback: ReturnType<typeof setTimeout>;

    function cancel() {
      clearTimeout(timer);
      clearTimeout(feedback);
      pending.current?.abort();
    }
    // 每轮完成后再安排下一轮. 手动刷新或保存配置时中止旧请求.
    async function refresh() {
      cancel();
      if (document.hidden) return;
      pending.current = new AbortController();
      const { signal } = pending.current;
      setBusy(true);
      try {
        const result = await loadDevices(AbortSignal.any([signal, AbortSignal.timeout(10_000)]));
        if (signal.aborted) return;
        if (!result) return onChange(null);
        setSnapshot(result);
        setUpdated(new Date());
        setError("");
      } catch (cause) {
        if (!signal.aborted) setError(message(cause));
      } finally {
        if (!signal.aborted) {
          feedback = setTimeout(() => setBusy(false), 450);
          timer = setTimeout(refresh, 10_000);
        }
      }
    }
    void refresh();
    document.addEventListener("visibilitychange", refresh);
    return () => {
      cancel();
      document.removeEventListener("visibilitychange", refresh);
    };
  }, [active, attempt, onChange]);

  function refresh() {
    pending.current?.abort();
    setAttempt(value => value + 1);
  }

  // 同步保存或冲突响应中的实际别名. 离线设备等待列表刷新后再使用新的忘记版本.
  function applyAlias(mac: string, alias: string) {
    refresh();
    setSnapshot(current => current && ({
      ...current,
      devices: current.devices.map(row => row.mac === mac
        ? { ...row, alias: alias || undefined, forgetRevision: undefined } : row),
    }));
  }

  // 以保存后回读的名单立即更新设备行. 解禁后等待刷新取得新的清理版本.
  function applyBlocks(result: DeviceBlocks | null) {
    blocks.apply(result);
    if (!result) return;
    refresh();
    setSnapshot(current => current && ({
      ...current,
      devices: current.devices.map(row => {
        if (row.blocked === undefined || row.blocked === result.has(row.mac)) return row;
        return { ...row, blocked: result.has(row.mac), forgetRevision: undefined };
      }),
    }));
  }

  return {
    rows: snapshot?.devices, routerTime: snapshot?.routerTime, timeZone: snapshot?.timeZone, updated, error, busy, refresh,
    online: snapshot?.devices.filter(row => row.online), offline: snapshot?.devices.filter(row => !row.online),
    offlineOpen, setOfflineOpen, applyAlias, scope, setScope,
    blocks, isBlocked, blockTarget, blockNames, rememberBlocked, showBlocks, applyBlocks, closeBlocks: () => setBlockTarget(undefined),
  };
}
