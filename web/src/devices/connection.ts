import type { Device } from "../api/devices.ts";

export function deviceBand({ connection, band }: Pick<Device, "connection" | "band">): string {
  if (connection !== "wifi") return "";
  if (band === "2g") return "2.4 GHz";
  if (band === "5g") return "5 GHz";
  if (band === "6g") return "6 GHz";
  return "";
}

const connections = {
  wifi: { title: "WiFi", icon: "wifi" },
  wired: { title: "有线", icon: "wired" },
  unknown: { title: "未知", icon: "lan" },
} as const;

export function deviceConnection(device: Device) {
  const { title, icon } = connections[device.connection];
  const band = deviceBand(device);
  return { icon, label: band ? title + " " + band : title };
}
