import { useEffect, useRef, useState } from "react";
import type { Session } from "../api/session";
import { createRefresh, initialStatus } from "./refresh";

export function useStatus(onChange: (session: Session | null) => void, visible: boolean) {
  const [state, setState] = useState(initialStatus);
  // 保持轮询计时器稳定, 交给最新的父组件回调处理会话变更.
  const listener = useRef(onChange);
  useEffect(() => { listener.current = onChange; }, [onChange]);
  const [{ start, setAuto, setVisible, refresh, signOut, rename }] = useState(() => createRefresh(
    state.auto,
    session => listener.current(session),
    patch => setState(status => ({ ...status, ...patch })),
  ));

  useEffect(start, [start]);
  useEffect(() => setVisible(visible), [visible, setVisible]);
  return { ...state, setAuto, refresh, signOut, rename };
}
