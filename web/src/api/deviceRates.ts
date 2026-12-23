import { validMAC, type DeviceScope } from "./devices.ts";
import { readJSON, request, responseError } from "./session.ts";
import type { Bytes } from "./traffic.ts";

// 速率允许小数字节. 无效项单独跳过, 保留同一批次内其他设备的读数.
export async function loadDeviceRates(signal: AbortSignal, scope: DeviceScope = "traffic") {
  const response = await request(scope === "traffic" ? "/api/session/device-rates" :
    `/api/session/device-rates?scope=${scope}`, "GET", undefined, signal);
  if (response.status === 401) return null;
  if (!response.ok) throw responseError(response, "traffic");
  const data = await readJSON<Record<string, Bytes>>(response, "traffic");
  if (!data || typeof data !== "object" || Array.isArray(data)) throw responseError(response, "traffic", 0);
  const rates = new Map<string, Bytes>();
  for (const [mac, value] of Object.entries(data)) {
    if (validMAC(mac) && Number.isFinite(value?.download) && value.download >= 0
      && Number.isFinite(value?.upload) && value.upload >= 0) rates.set(mac.toLowerCase(), value);
  }
  return rates;
}
