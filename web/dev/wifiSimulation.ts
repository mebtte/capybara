import { SessionError } from "../src/api/session.ts";
import {
  prepareWiFiUpdate, wiFiBandError, wiFiEditError, wiFiError, wiFiTrafficScopes,
  type WiFiAPI, type WiFiConfig, type WiFiNetwork, type WiFiRef, type WiFiUpdate,
} from "../src/api/wifi.ts";
import { activeLimit } from "../src/api/wifiValidation.ts";
import { bandIDs } from "../src/wifi/bands.ts";
import { editRadio, mt6000Radios, radioSnapshot, type FiveGHzState } from "./radioSimulation.ts";
import { simulateHealth } from "./wifiHealth.ts";
import { wifiTraffic } from "./wifiTraffic.ts";

// 每个独立 WiFi 占用一个 /24 网段, 同名双频共用网关. 删除后可重新分配空闲网段.
function nextGateway(config: WiFiConfig, action: "wifi" | "wifiEdit"): string {
  for (let subnet = 240; subnet <= 254; subnet++) {
    const prefix = `192.168.${subnet}.`;
    if (!config.networks.some(row => row.gateway?.startsWith(prefix))) return prefix + "1";
  }
  throw new SessionError(409, action);
}

const defaults = { revision: "0".repeat(32), disabled: false, canToggle: true, canChangeBands: true };

function mt6000(): WiFiConfig {
  return {
    radios: mt6000Radios(),
    traffic: { home: wifiTraffic(896, 128), iot: wifiTraffic(4, 2) },
    trafficInternet: { home: wifiTraffic(768, 96), iot: wifiTraffic(0, 0) },
    trafficLAN: { home: wifiTraffic(128, 32), iot: wifiTraffic(4, 2) },
    networks: [
      {
        ...defaults, id: "home", ssid: "客厅", radio: "radio0", secondary: "radio1",
        encryption: "sae-mixed", internet: true, lan: true, admin: true, connected: 5, gateway: "192.168.240.1",
      },
      {
        ...defaults, id: "iot", ssid: "智能家居", radio: "radio0",
        encryption: "psk2", internet: false, lan: false, admin: false, connected: 2, gateway: "192.168.241.1",
      },
    ],
  };
}

// 本地调试同时展示独立网段和安装前已桥接 LAN 的热点.
export function mt6000WithSharedWiFi(): WiFiConfig {
  const config = mt6000();
  config.traffic!.default_radio1 = wifiTraffic(128, 16, true);
  config.networks.push({
    ...defaults, id: "default_radio1", ssid: "书房", radio: "radio1",
    encryption: "psk2", internet: true, adminInherited: true, connected: 1,
  });
  return config;
}

// 每个页面独享模拟配置, 测试可传入旧版网络以验证迁移.
export function simulateWiFi(hardware: boolean | WiFiConfig = true): WiFiAPI & { set5GHzState(state: FiveGHzState): void } {
  const config: WiFiConfig = typeof hardware === "object" ? structuredClone(hardware)
    : hardware ? mt6000() : { radios: [], networks: [] };
  let fiveGHz: FiveGHzState = "running";
  const snapshot = () => radioSnapshot(config, fiveGHz);
  let counter = 0;
  function findNetwork(ref: WiFiRef, action: "wifiEdit" | "wifiDelete" = "wifiEdit") {
    const item = config.networks.find(n => n.id === ref.id && n.radio === ref.radio && n.ssid === ref.ssid);
    // 主网卡保留时另一端仍可增减或更换副网卡, 写入前核对整组.
    if (!item || item.secondary !== ref.secondary || item.revision !== ref.revision) throw new SessionError(409, action);
    return item;
  }
  function findManaged(ref: WiFiRef, action: "wifiEdit" | "wifiDelete" = "wifiEdit") {
    const item = findNetwork(ref, action);
    if (!item.canToggle) throw new SessionError(409, action);
    return item;
  }
  function checkAccess(ref: WiFiNetwork, item: WiFiNetwork) {
    if (!item.canToggle || (ref.gateway ?? "") !== (item.gateway ?? "") || ref.internet !== item.internet ||
      !!ref.lan !== !!item.lan || !!ref.admin !== !!item.admin) throw new SessionError(409, "wifiEdit");
  }
  // 先校验所有目标频段, 再一次性启用无线设备, 保护同一设备上的其他热点.
  function enableRadios(ids: string[], currentID?: string) {
    const action = currentID ? "wifiEdit" : "wifi";
    const radios = ids.map(id => {
      const radio = config.radios.find(r => r.id === id);
      if (!radio) throw new SessionError(409, action);
      if (radio.disabled && config.networks.some(n => n.id !== currentID && !n.disabled && bandIDs(n).includes(id))) {
        throw new SessionError(409, action);
      }
      return radio;
    });
    for (const radio of radios) radio.disabled = false;
  }
  // 在副本中准备全部变更. 网段耗尽或无线设备启用失败时保留原配置.
  function applyChanges(item: WiFiNetwork, fields: WiFiUpdate) {
    const next = { ...item };
    if (fields.access) {
      next.gateway ??= nextGateway(config, "wifiEdit");
      delete next.adminInherited;
      Object.assign(next, fields.access);
      if (fields.access.limit && !activeLimit(fields.access.limit)) delete next.limit;
    }
    if (fields.radios) {
      if (!item.canToggle || !item.canChangeBands) throw new SessionError(409, "wifiEdit");
      next.radio = fields.radios[0];
      if (fields.radios.length === 2) next.secondary = fields.radios[1];
      else delete next.secondary;
    }
    if (fields.newSSID) next.ssid = fields.newSSID;
    if (fields.enabled !== undefined) next.disabled = !fields.enabled;
    if (fields.encryption) next.encryption = fields.encryption;
    else if (fields.password && item.encryption === "none") {
      const radio = config.radios.find(r => r.id === next.radio);
      next.encryption = radio?.band === "6g" ? "sae" : "psk2";
    }
    // 模拟终端重新关联, 仅保存公开字段.
    if (next.ssid !== item.ssid || fields.password || fields.encryption || next.disabled !== item.disabled) next.connected = 0;
    if (!next.disabled && (fields.radios || fields.enabled)) enableRadios(bandIDs(next), next.id);
    // 模拟器按单个热点递增版本. 密码只更新版本号, 运行状态和连接数独立刷新.
    if (fields.password || JSON.stringify(next) !== JSON.stringify(item)) {
      next.revision = (BigInt("0x" + item.revision) + 1n).toString(16).padStart(32, "0").slice(-32);
    }
    config.networks[config.networks.indexOf(item)] = next;
    return snapshot();
  }
  return {
    set5GHzState(state) { fiveGHz = state; },
    async loadWiFi() { return snapshot(); },
    async checkWiFiHealth(ref, signal) {
      signal?.throwIfAborted();
      const current = snapshot().networks.find(n => n.id === ref.id);
      if (!current || current.revision !== ref.revision) throw new SessionError(409, "wifiHealth");
      return simulateHealth(current);
    },
    async setWiFiRadio(ref, input) {
      editRadio(config, ref, input);
      return snapshot();
    },
    async addWiFi(input) {
      if (wiFiError(input, config)) throw new SessionError(400, "wifi");
      const { ssid, radio, secondary, encryption, enabled = true, internet, lan = false, admin = false } = input;
      const gateway = nextGateway(config, "wifi");
      if (enabled) enableRadios(bandIDs(input));
      let id: string;
      do { id = "ap" + ++counter; } while (config.networks.some(row => row.id === id));
      const limit = activeLimit(input.limit);
      config.networks.push({
        ...defaults, id, ssid, radio, secondary, encryption, disabled: !enabled,
        internet, lan, admin, connected: 0, gateway, ...(limit && { limit }),
      });
      return snapshot();
    },
    async editWiFi(ref, newSSID, password = "") {
      const item = findNetwork(ref);
      if (wiFiEditError(item, newSSID, password, config)) throw new SessionError(400, "wifi");
      return applyChanges(item, { newSSID, password });
    },
    async updateWiFi(ref, update) {
      const item = findNetwork(ref);
      const fields = prepareWiFiUpdate(ref, update, config);
      if (typeof fields === "string" || !Object.keys(fields).length) throw new SessionError(400, "wifi");
      if (fields.access) checkAccess(ref, item);
      if ((fields.password || fields.encryption) && ref.encryption !== item.encryption) throw new SessionError(409, "wifiEdit");
      return applyChanges(item, fields);
    },
    async deleteWiFi(ref) {
      const item = findManaged(ref, "wifiDelete");
      config.networks = config.networks.filter(n => n !== item);
      for (const scope of wiFiTrafficScopes) delete config[scope]?.[item.id];
      return snapshot();
    },
    async setWiFiAccess(ref, internet, lan, admin) {
      const item = findManaged(ref);
      if ([internet, lan, admin].some(value => typeof value !== "boolean")) throw new SessionError(400, "wifi");
      checkAccess(ref, item);
      return applyChanges(item, { access: { internet, lan, admin } });
    },
    async setWiFiEnabled(ref, enabled) {
      if (typeof enabled !== "boolean") throw new SessionError(400, "wifi");
      return applyChanges(findNetwork(ref), { enabled });
    },
    async setWiFiBands(ref, radios) {
      const item = findManaged(ref);
      if (!item.canChangeBands) throw new SessionError(409, "wifiEdit");
      if (wiFiBandError(radios, config, item.ssid, item.id)) throw new SessionError(400, "wifi");
      return applyChanges(item, { radios });
    },
  };
}
