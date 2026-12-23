import { readJSON, request, responseError, SessionError } from "./session.ts";
import { readTrafficHistory, type TrafficHistory } from "./traffic.ts";
import { validRateLimit, type RateLimit } from "./limits.ts";
import { readRuntime, type WiFiBandRuntime } from "./wifiRuntime.ts";
import { checkWiFiHealth } from "./wifiHealth.ts";
import { readRadioSettings, wiFiRadioDfs, wiFiRadioError, type WiFiRadioInput, type WiFiRadioSettings } from "./radio.ts";
import {
  activeLimit, expectedAccess, expectedRadios, passwordError, prepareWiFiUpdate, ssidError, validAccess,
  validGateway, validID, validRadios, validRef, wiFiError,
} from "./wifiValidation.ts";

export { canEditWiFiPassword, prepareWiFiUpdate, wiFiBandError, wiFiEditError, wiFiError } from "./wifiValidation.ts";
export { wiFiRadioDfs, wiFiRadioError, type WiFiRadioInput, type WiFiRadioSettings, type WiFiBandRuntime };

export const wiFiTrafficScopes = ["traffic", "trafficInternet", "trafficLAN"] as const;
export type WiFiTrafficScope = typeof wiFiTrafficScopes[number];

export interface WiFiConfig extends Partial<Record<WiFiTrafficScope, Record<string, TrafficHistory>>> {
  radios: WiFiRadio[];
  networks: WiFiNetwork[];
}

export interface WiFiRadio {
  id: string;
  band: string;
  disabled: boolean;
  settings?: WiFiRadioSettings;
}

export interface WiFiRef {
  id: string;
  revision: string;
  radio: string;
  secondary?: string;
  ssid: string;
}

export interface WiFiNetwork extends WiFiRef {
  encryption: string;
  disabled: boolean;
  internet: boolean;
  lan?: boolean;
  admin?: boolean;
  // 原有共享网络沿用 OpenWrt 的防火墙规则, 实际权限取决于这些规则.
  adminInherited?: boolean;
  gateway?: string;
  canToggle: boolean;
  canChangeBands: boolean;
  connected?: number | null;
  runtime?: WiFiBandRuntime[];
  limit?: RateLimit;
}

export interface WiFiInput {
  radio: string;
  secondary?: string;
  ssid: string;
  encryption: "psk2" | "sae-mixed" | "sae" | "none";
  password?: string;
  enabled?: boolean;
  internet: boolean;
  lan?: boolean;
  admin?: boolean;
  limit?: RateLimit;
}

export type WiFiAccess = { internet: boolean; lan: boolean; admin: boolean };

export interface WiFiUpdate {
  newSSID?: string;
  password?: string;
  encryption?: Exclude<WiFiInput["encryption"], "none">;
  enabled?: boolean;
  radios?: string[];
  access?: WiFiAccess & { limit?: RateLimit };
}

const endpoint = "/api/session/wifi";

async function readWiFi(response: Response, action: "wifi" | "wifiRadio" = "wifi"): Promise<WiFiConfig | null> {
  if (response.status === 401) return null;
  if (response.status !== 200) throw responseError(response, action);
  const data = await readJSON<WiFiConfig>(response, action);
  if (!Array.isArray(data?.radios) || !Array.isArray(data.networks)) throw responseError(response, action, 0);
  // 只保留列表展示所需的公开字段, 密码仅用于新增和编辑请求.
  const radios = data.radios.map(row => {
    if (!validID(row?.id) || typeof row.band !== "string" || typeof row.disabled !== "boolean") {
      throw responseError(response, action, 0);
    }
    const radio: WiFiRadio = { id: row.id, band: row.band, disabled: row.disabled };
    if (row.settings !== undefined) {
      radio.settings = readRadioSettings(row.settings);
      if (!radio.settings) throw responseError(response, action, 0);
    }
    return radio;
  });
  const networks = data.networks.map(row => {
    if (!validRef(row) || typeof row.encryption !== "string" || typeof row.disabled !== "boolean"
      || (row.canChangeBands !== undefined && typeof row.canChangeBands !== "boolean")
      || (row.connected != null && (!Number.isSafeInteger(row.connected) || row.connected < 0))
      || (row.lan !== undefined && typeof row.lan !== "boolean")
      || (row.admin !== undefined && typeof row.admin !== "boolean")
      || (row.adminInherited !== undefined && typeof row.adminInherited !== "boolean")
      || (row.gateway !== undefined && !validGateway(row.gateway))
      || (row.limit !== undefined && !validRateLimit(row.limit))
      || typeof row.internet !== "boolean" || typeof row.canToggle !== "boolean") {
      throw responseError(response, action, 0);
    }
    // 旧版接口缺省频段编辑能力. 连接数未知时保留空值, 与零台设备分开显示.
    const { id, radio, ssid, encryption, disabled, internet, canToggle, canChangeBands = false } = row;
    const network: WiFiNetwork = { id, revision: row.revision, radio, ssid, encryption, disabled, internet, canToggle, canChangeBands };
    if (row.secondary !== undefined) network.secondary = row.secondary;
    if (row.connected !== undefined) network.connected = row.connected;
    if (row.runtime !== undefined) network.runtime = readRuntime(row.runtime, radio, row.secondary);
    if (row.lan !== undefined) network.lan = row.lan;
    if (row.admin !== undefined) network.admin = row.admin;
    if (row.adminInherited !== undefined) network.adminInherited = row.adminInherited;
    if (row.gateway !== undefined) network.gateway = row.gateway;
    const limit = activeLimit(row.limit);
    if (limit) network.limit = limit;
    return network;
  });
  // 按本次配置中的热点 ID 读取统计. 同名热点可分别计量, 单项统计缺失时仍可编辑 WiFi.
  const config: WiFiConfig = { radios, networks };
  for (const scope of wiFiTrafficScopes) {
    const samples = data[scope];
    if (!samples || typeof samples !== "object" || Array.isArray(samples)) continue;
    const traffic: Record<string, TrafficHistory> = Object.create(null);
    for (const { id } of networks) {
      const history = readTrafficHistory(samples[id], true);
      if (history?.daily) traffic[id] = history;
    }
    config[scope] = traffic;
  }
  return config;
}

export async function loadWiFi(signal?: AbortSignal): Promise<WiFiConfig | null> {
  return readWiFi(await request(endpoint, "GET", undefined, signal));
}

export async function addWiFi(input: WiFiInput): Promise<WiFiConfig | null> {
  if (wiFiError(input)) throw new SessionError(400, "wifi");
  const { radio, secondary, ssid, encryption, password, enabled, internet, lan = false, admin = false } = input;
  // 单频沿用字符串字段, 双频按选择顺序发送两个无线设备 ID.
  const body = {
    radio: secondary === undefined ? radio : [radio, secondary], ssid, encryption,
    password: encryption === "none" ? undefined : password, enabled, internet, lan, admin,
    limit: activeLimit(input.limit),
  };
  return readChange(await request(endpoint, "POST", body, AbortSignal.timeout(60_000)), "wifi");
}

// 以弹窗打开时的全部网卡核对操作范围, 与用户选择的目标频段分开提交.
function reference(ref: WiFiRef) {
  if (!validRef(ref)) throw new SessionError(400, "wifi");
  return { id: ref.id, revision: ref.revision, radio: ref.radio, ssid: ref.ssid, expectedRadios: expectedRadios(ref) };
}

function readChange(response: Response, action: "wifi" | "wifiEdit" | "wifiDelete" | "wifiRadio" = "wifiEdit") {
  // 热点和共享网卡都可能触发上次编辑的恢复. 用专用响应头区分恢复完成与普通配置冲突.
  if (response.status === 409) {
    const recovered = response.headers.get("X-Capybara-WiFi-Recovered") === "1";
    throw responseError(response, recovered ? "wifiRecovered" : action);
  }
  if (response.status === 424) throw responseError(response, "wifi");
  return readWiFi(response, action === "wifiRadio" ? "wifiRadio" : "wifi");
}

export async function deleteWiFi(ref: WiFiRef): Promise<WiFiConfig | null> {
  return readChange(await request(endpoint, "DELETE", reference(ref), AbortSignal.timeout(60_000)), "wifiDelete");
}

export async function editWiFi(ref: WiFiRef, newSSID: string, password = ""): Promise<WiFiConfig | null> {
  if (ssidError(newSSID) || (password !== "" && passwordError(password))) throw new SessionError(400, "wifi");
  // 原名称用于核对目标. 空密码省略字段, 由路由器保留现有凭据.
  const body = { ...reference(ref), newSSID, password: password || undefined };
  return readChange(await request(endpoint, "PATCH", body, AbortSignal.timeout(60_000)));
}

export async function updateWiFi(network: WiFiNetwork, update: WiFiUpdate): Promise<WiFiConfig | null> {
  const fields = prepareWiFiUpdate(network, update);
  if (typeof fields === "string" || !Object.keys(fields).length) throw new SessionError(400, "wifi");
  const access = fields.access && { ...fields.access, expectedAccess: expectedAccess(network) };
  const body = { ...reference(network), update: { ...fields, access } };
  return readChange(await request(endpoint, "PATCH", body, AbortSignal.timeout(90_000)));
}

export async function setWiFiAccess(
  network: WiFiNetwork, internet: boolean, lan: boolean, admin: boolean,
): Promise<WiFiConfig | null> {
  const ref = reference(network);
  // 弹窗确认时携带打开时的权限. 连接数和无线状态变化仍允许提交.
  const before = expectedAccess(network);
  if (!validAccess({ internet, lan, admin }) || !validAccess(before)
    || (before.gateway && !validGateway(before.gateway))) throw new SessionError(400, "wifi");
  const body = { ...ref, internet, lan, admin, expectedAccess: before };
  return readChange(await request(endpoint, "PUT", body, AbortSignal.timeout(90_000)));
}

// 单独提交目标启用状态, 保留路由器上的频段和访问权限.
export async function setWiFiEnabled(ref: WiFiRef, enabled: boolean): Promise<WiFiConfig | null> {
  if (typeof enabled !== "boolean") throw new SessionError(400, "wifi");
  const body = { ...reference(ref), enabled };
  return readChange(await request(endpoint, "PATCH", body, AbortSignal.timeout(60_000)));
}

export async function setWiFiBands(ref: WiFiRef, radios: string[]): Promise<WiFiConfig | null> {
  if (!validRadios(radios)) throw new SessionError(400, "wifi");
  const body = { ...reference(ref), radios: [...radios] };
  return readChange(await request(endpoint, "PATCH", body, AbortSignal.timeout(60_000)));
}

export async function setWiFiRadio(radio: WiFiRadio, input: WiFiRadioInput): Promise<WiFiConfig | null> {
  if (!validID(radio?.id) || radio.id.length > 64 || !radio.settings
    || !readRadioSettings(radio.settings) || wiFiRadioError(radio, input)) throw new SessionError(400, "wifiRadio");
  // 版本号对应用户确认的配置和影响范围. 只提交网卡标识及可编辑字段.
  const { channel, htmode, txpower } = input;
  const body = { id: radio.id, revision: radio.settings.revision, channel, htmode, txpower };
  return readChange(await request("/api/session/wifi-radio", "PUT", body, AbortSignal.timeout(60_000)), "wifiRadio");
}

export const wifiAPI = {
  loadWiFi, checkWiFiHealth, addWiFi, editWiFi, updateWiFi, deleteWiFi, setWiFiAccess, setWiFiEnabled, setWiFiBands, setWiFiRadio,
};
export type WiFiAPI = typeof wifiAPI;
