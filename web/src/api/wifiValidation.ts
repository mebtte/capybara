import type { WiFiAccess, WiFiConfig, WiFiInput, WiFiNetwork, WiFiRef, WiFiUpdate } from "./wifi.ts";
import { validRateLimit, type RateLimit } from "./limits.ts";
import { isRevision } from "./revision.ts";
import { validIPv4 as validGateway } from "./ipv4.ts";

export { validGateway };

const encoder = new TextEncoder();

export function validID(id: string): boolean {
  return typeof id === "string" && /^[A-Za-z0-9_]+$/.test(id);
}

export function ssidError(ssid: string): string {
  // 按 UTF-8 字节数限制 SSID, 保留名称前后的空格. 编码前先检查孤立代理项.
  if (typeof ssid !== "string" || !/\P{White_Space}/u.test(ssid)) return "请输入 WiFi 名称";
  if (/[\p{Cc}\p{Cs}]/u.test(ssid)) return "请去掉 WiFi 名称中的控制字符或无效字符";
  return encoder.encode(ssid).length > 32 ? "WiFi 名称最多 32 个 UTF-8 字节" : "";
}

export function passwordError(password: string): string {
  return typeof password === "string" && /^[\x20-\x7e]{8,63}$/.test(password)
    ? "" : "WiFi 密码需为 8 到 63 个可打印的 ASCII 字符";
}

export function expectedRadios({ radio, secondary }: WiFiRef): string[] {
  return secondary === undefined ? [radio] : [radio, secondary];
}

export function validRef(ref: WiFiRef): boolean {
  return validID(ref?.id) && isRevision(ref.revision) && validRadios(expectedRadios(ref)) && !ssidError(ref.ssid);
}

export function validRadios(radios: string[]): boolean {
  return Array.isArray(radios) && validID(radios[0]) && (radios.length === 1 ||
    (radios.length === 2 && validID(radios[1]) && radios[0] !== radios[1]));
}

export function wiFiBandError(radios: string[], config: WiFiConfig, ssid: string, excludeID?: string): string {
  if (!validRadios(radios)) return "请选择一到两个不同的无线设备";
  const bands = radios.map(id => config.radios.find(row => row.id === id)?.band);
  if (bands.includes(undefined)) return "请选择当前路由器的无线设备";
  if (bands.length === 2 && !(bands.includes("2g") && bands.includes("5g"))) {
    return "双频 WiFi 需要同时选择 2.4 GHz 和 5 GHz";
  }
  if (excludeID !== undefined && bands[0] !== "2g" && bands[0] !== "5g") {
    return "切换频段时请选择 2.4 GHz 或 5 GHz";
  }
  return duplicateError(radios, config, ssid, excludeID);
}

// 双频网络在两个无线设备上都占用此名称. 编辑时只排除当前网络自身.
function duplicateError(radios: string[], config: WiFiConfig, ssid: string, excludeID?: string): string {
  const duplicate = config.networks.some(row => row.id !== excludeID && row.ssid === ssid
    && radios.some(id => id === row.radio || id === row.secondary));
  return duplicate ? "所选无线设备已有同名 WiFi" : "";
}

export function canEditWiFiPassword(encryption: string): boolean {
  // OpenWrt 的个人认证模式可附带 +ccmp 等加密套件.
  const mode = encryption.split("+", 1)[0];
  return encryption === "none" || ["psk", "psk2", "psk-mixed", "sae", "sae-mixed"].includes(mode);
}

export function wiFiEditError(network: WiFiNetwork, newSSID: string, password: string, config: WiFiConfig): string {
  if (newSSID !== network.ssid) {
    const error = ssidError(newSSID) || duplicateError(expectedRadios(network), config, newSSID, network.id);
    if (error) return error;
  }
  if (password === "") return "";
  return canEditWiFiPassword(network.encryption) ? passwordError(password) : "当前认证方式仅支持修改 WiFi 名称";
}

export function expectedAccess(network: WiFiNetwork) {
  return {
    gateway: network.gateway ?? "", internet: network.internet, lan: network.lan ?? false, admin: network.admin ?? false,
  };
}

export function validAccess(access: WiFiAccess) {
  return typeof access?.internet === "boolean" && typeof access.lan === "boolean" && typeof access.admin === "boolean";
}

// 创建和列表只保留生效的方向组合. 编辑时显式提交双向 0 来取消限速.
export function activeLimit(limit?: RateLimit) {
  return limit && (limit.upload || limit.download) ? { upload: limit.upload, download: limit.download } : undefined;
}

// 表单校验, 同源请求和模拟器共用变更筛选. 保留密码和名称的首尾空格.
export function prepareWiFiUpdate(network: WiFiNetwork, update: WiFiUpdate, config?: WiFiConfig): WiFiUpdate | string {
  if (!validRef(network) || !update || typeof network.encryption !== "string") return "请重新加载 WiFi 列表";
  const fields: WiFiUpdate = {};
  const { newSSID, password, encryption, enabled, radios, access } = update;
  if (newSSID !== undefined && newSSID !== network.ssid) {
    const error = ssidError(newSSID);
    if (error) return error;
    fields.newSSID = newSSID;
  }
  const original = expectedRadios(network);
  if (radios !== undefined) {
    if (!validRadios(radios)) return "请选择一到两个不同的无线设备";
    if (radios.length !== original.length || !original.every(id => radios.includes(id))) {
      if (!network.canToggle || !network.canChangeBands) return "当前 WiFi 的频段由系统管理";
      fields.radios = [...radios];
    }
  }
  // 同时改名和迁移频段时, 按最终的名称与无线设备组合查重.
  if (config) {
    const error = fields.radios ? wiFiBandError(fields.radios, config, newSSID ?? network.ssid, network.id)
      : fields.newSSID && duplicateError(original, config, fields.newSSID, network.id);
    if (error) return error;
  }
  if (enabled !== undefined && enabled !== !network.disabled) {
    if (typeof enabled !== "boolean") return "请选择是否启用 WiFi";
    fields.enabled = enabled;
  }
  if (password !== undefined && password !== "") {
    const error = passwordError(password);
    if (error) return error;
    fields.password = password;
  }
  const mode = network.encryption.split("+", 1)[0];
  if (encryption !== undefined && encryption !== mode) {
    if (!["psk2", "sae-mixed", "sae"].includes(encryption)) return "请选择加密方式";
    if (mode === "none" && !fields.password) return "请为开放 WiFi 设置密码";
    fields.encryption = encryption;
  }
  if (fields.password || fields.encryption) {
    if (!canEditWiFiPassword(network.encryption)) return "此 WiFi 使用自定义认证, 请在 LuCI 中管理";
    const six = config?.radios.find(row => row.id === (fields.radios ?? original)[0])?.band === "6g";
    if (six && (fields.encryption ?? (mode === "none" ? "sae" : mode)) !== "sae") return "6 GHz 频段仅支持 WPA3";
  }
  if (access !== undefined) {
    const before = expectedAccess(network);
    if (!network.canToggle) return "此 WiFi 的访问权限由系统管理";
    if (!validAccess(access) || !validAccess(before) || (before.gateway && !validGateway(before.gateway))) {
      return "请核对 WiFi 访问权限";
    }
    const { internet, lan, admin, limit } = access;
    if (limit !== undefined && !validRateLimit(limit)) return "请核对 WiFi 限速";
    // 原速率由整个热点的 revision 核对, 只在实际调整时附带新值.
    const changed = limit && (limit.upload !== (network.limit?.upload ?? 0) || limit.download !== (network.limit?.download ?? 0));
    // 旧共享网络即便保持原权限, 也要让路由器为其分配独立网段.
    if (changed || !before.gateway || internet !== before.internet || lan !== before.lan || admin !== before.admin) {
      fields.access = { internet, lan, admin };
      if (changed) fields.access.limit = { upload: limit.upload, download: limit.download };
    }
  }
  return fields;
}

export function wiFiError(input: WiFiInput, config?: WiFiConfig): string {
  if (!validID(input?.radio)) return "请选择无线设备";
  const radios = input.secondary === undefined ? [input.radio] : [input.radio, input.secondary];
  if (!validRadios(radios)) return "请选择不同的无线设备";
  const error = ssidError(input.ssid) || (config && wiFiBandError(radios, config, input.ssid));
  if (error) return error;
  const radio = config?.radios.find(row => row.id === input.radio);
  if (radio?.band === "6g" && input.encryption !== "sae") return "6 GHz 频段仅支持 WPA3";
  if (input.encryption === "none") {
    if (input.password !== undefined && input.password !== "") return "请清空开放 WiFi 的密码";
  } else {
    if (!["psk2", "sae-mixed", "sae"].includes(input.encryption)) return "请选择加密方式";
    const passwordIssue = passwordError(input.password ?? "");
    if (passwordIssue) return passwordIssue;
  }
  if (input.enabled !== undefined && typeof input.enabled !== "boolean") return "请选择是否启用 WiFi";
  if (typeof input.internet !== "boolean") return "请选择是否允许访问公网";
  if (input.lan !== undefined && typeof input.lan !== "boolean") return "请选择是否允许与有线 LAN 互访";
  if (input.admin !== undefined && typeof input.admin !== "boolean") return "请选择是否允许访问管理页";
  if (input.limit !== undefined && !validRateLimit(input.limit)) return "请核对 WiFi 限速";
  return "";
}
