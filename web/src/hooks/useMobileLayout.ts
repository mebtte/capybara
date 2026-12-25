import { useSyncExternalStore } from "react";

const mobile = window.matchMedia("(max-width: 740px)");

function subscribe(update: () => void) {
  mobile.addEventListener("change", update);
  return () => mobile.removeEventListener("change", update);
}

function isMobile() {
  return mobile.matches;
}

export function useMobileLayout() {
  return useSyncExternalStore(subscribe, isMobile);
}
