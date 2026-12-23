import { strict as assert } from "node:assert";
import { test } from "node:test";
import { message, SessionError } from "../src/api/session.ts";
import {
  addWiFi, canEditWiFiPassword, deleteWiFi, editWiFi, loadWiFi, setWiFiBands, setWiFiAccess, setWiFiEnabled,
  prepareWiFiUpdate, updateWiFi, wifiAPI, wiFiBandError, wiFiEditError, wiFiError,
  type WiFiConfig, type WiFiInput, type WiFiNetwork, type WiFiRef, type WiFiUpdate,
} from "../src/api/wifi.ts";

const path = "/api/session/wifi";
const ref: WiFiRef = { id: "default_radio0", revision: "a".repeat(32), radio: "radio0", ssid: "Home" };
const singleTarget = { ...ref, expectedRadios: ["radio0"] };
const dualTarget = { ...ref, expectedRadios: ["radio0", "radio1"] };
const network: WiFiNetwork = {
  ...ref, encryption: "psk2", disabled: false, internet: true, canToggle: true, canChangeBands: true,
};
const config: WiFiConfig = {
  radios: [
    { id: "radio0", band: "2g", disabled: false },
    { id: "radio1", band: "5g", disabled: true },
    { id: "radio2", band: "6g", disabled: false },
  ],
  networks: [network],
};
const input = {
  radio: "radio0", ssid: " 客厅 📶 ", encryption: "sae-mixed", password: " abc~123 ", internet: false,
} satisfies WiFiInput;

test("同源读取支持取消, 仅返回公开字段, 无无线设备时保留空列表", async t => {
  const { signal } = new AbortController();
  const api = t.mock.method(globalThis, "fetch", async (url: string, init: RequestInit) => {
    assert.equal(url, path);
    assert.equal(init.method, "GET");
    assert.equal(init.mode, "same-origin");
    assert.equal(init.cache, "no-store");
    assert.equal(init.redirect, "error");
    assert.equal(init.signal, signal);
    assert.equal(init.body, undefined);
    return Response.json({ ...config, networks: [{ ...network, password: "private" }] });
  });
  assert.deepEqual(await loadWiFi(signal), config);
  const empty = { radios: [], networks: [] };
  api.mock.mockImplementation(() => Response.json(empty));
  assert.deepEqual(await loadWiFi(), empty);
});

test("兼容旧版频段字段, 连接数区分未知, 零和实际台数", async t => {
  const api = t.mock.method(globalThis, "fetch",
    async () => Response.json({ ...config, networks: [{ ...network, canChangeBands: undefined }] }));
  assert.deepEqual((await loadWiFi())?.networks, [{ ...network, canChangeBands: false }]);
  for (const connected of [null, 0, 12]) {
    const row = {
      ...network, secondary: "radio1", connected, gateway: "192.168.240.1", lan: connected === 0, admin: connected === 12,
    };
    api.mock.mockImplementation(() => Response.json({ ...config, networks: [row] }));
    assert.deepEqual((await loadWiFi())?.networks, [row]);
  }
});

test("共享热点保留管理页权限来源, 修改名称仅提交名称和热点标识", async t => {
  const shared = { ...network, adminInherited: true };
  const sent: unknown[] = [];
  t.mock.method(globalThis, "fetch", async (_url: string, init: RequestInit) => {
    if (init.body) sent.push(JSON.parse(String(init.body)));
    return Response.json({ ...config, networks: [shared] });
  });
  const current = (await loadWiFi())!.networks[0];
  assert.deepEqual(current, shared);
  await updateWiFi(current, { newSSID: "家里" });
  assert.deepEqual(sent, [{ ...singleTarget, update: { newSSID: "家里" } }]);
});

test("新增保留 SSID 和密码首尾空格, 默认关闭有线 LAN 互访和管理页, 删除只提交必要字段", async t => {
  const signal = new AbortController().signal;
  const timeout = t.mock.method(AbortSignal, "timeout", () => signal);
  const sent: unknown[] = [];
  t.mock.method(globalThis, "fetch", async (url: string, init: RequestInit) => {
    assert.equal(url, path);
    assert.equal(init.mode, "same-origin");
    assert.equal(init.redirect, "error");
    assert.equal(init.signal, signal);
    const headers = new Headers(init.headers);
    assert.equal(headers.get("X-Capybara-Request"), "1");
    assert.equal(headers.get("Content-Type"), "application/json");
    sent.push([init.method, JSON.parse(String(init.body))]);
    return Response.json(config);
  });
  const form = { ...input, id: "extra" };
  assert.deepEqual(await addWiFi(form), config);
  assert.deepEqual(await addWiFi({ ...form, lan: true }), config);
  assert.deepEqual(await deleteWiFi(network), config);
  const dual = { ...network, secondary: "radio1", connected: 5, admin: true };
  assert.deepEqual(await deleteWiFi(dual), config);
  assert.deepEqual(sent, [
    ["POST", { ...input, lan: false, admin: false }], ["POST", { ...input, lan: true, admin: false }],
    ["DELETE", singleTarget], ["DELETE", dualTarget],
  ]);
  assert.deepEqual(timeout.mock.calls.map(call => call.arguments[0]), Array(4).fill(60_000));
});

test("新增开放 WiFi 需要显式选择, 提交时省略密码, 6 GHz 仍要求 WPA3", async t => {
  const sent: unknown[] = [];
  t.mock.method(globalThis, "fetch", async (_url: string, init: RequestInit) => {
    sent.push(JSON.parse(String(init.body)));
    return Response.json(config);
  });
  const open: WiFiInput = { radio: "radio0", ssid: "访客", encryption: "none", internet: true };
  assert.equal(wiFiError(open, config), "");
  assert.equal(wiFiError({ ...open, secondary: "radio1", password: "" }, config), "");
  assert.match(wiFiError({ ...open, radio: "radio2" }, config), /WPA3/);
  assert.match(wiFiError({ ...open, ssid: ref.ssid }, config), /同名/);
  for (const password of [" ", "example-123", null]) {
    await assert.rejects(addWiFi({ ...open, password } as WiFiInput), { status: 400 });
  }
  for (const encryption of ["psk2", "sae-mixed", "sae"] as const) {
    await assert.rejects(addWiFi({ ...open, encryption }), { status: 400 });
    await assert.rejects(addWiFi({ ...open, encryption, password: "" }), { status: 400 });
  }
  await addWiFi({ ...open, password: "" });
  assert.deepEqual(sent, [{ ...open, lan: false, admin: false }]);
});

test("新增时可指定启用状态, 同源 PATCH 携带原始频段和目标状态", async t => {
  const timeout = t.mock.method(AbortSignal, "timeout", () => new AbortController().signal);
  const dual = { ...network, secondary: "radio1", lan: true, admin: true, connected: 5 };
  const sent: unknown[] = [];
  t.mock.method(globalThis, "fetch", async (url: string, init: RequestInit) => {
    assert.equal(url, path);
    assert.equal(init.mode, "same-origin");
    assert.equal(init.redirect, "error");
    const headers = new Headers(init.headers);
    assert.equal(headers.get("X-Capybara-Request"), "1");
    assert.equal(headers.get("Content-Type"), "application/json");
    const body = JSON.parse(String(init.body));
    sent.push([init.method, body]);
    return Response.json({ ...config, networks: [{ ...dual, disabled: !body.enabled, connected: 0 }] });
  });
  for (const enabled of [false, true]) {
    const expected = { ...config, networks: [{ ...dual, disabled: !enabled, connected: 0 }] };
    assert.deepEqual(await addWiFi({ ...input, enabled }), expected);
    assert.deepEqual(sent.at(-1), ["POST", { ...input, lan: false, admin: false, enabled }]);
    assert.deepEqual(await wifiAPI.setWiFiEnabled(dual, enabled), expected);
    assert.deepEqual(sent.at(-1), ["PATCH", { ...dualTarget, enabled }]);
  }
  assert.deepEqual(timeout.mock.calls.map(call => call.arguments[0]), Array(4).fill(60_000));
});

test("编辑 PATCH 以原 SSID 标识网络, 保留首尾空格, 密码留空时省略该字段", async t => {
  const sent: unknown[] = [];
  const dual = { ...network, secondary: "radio1", connected: 5, admin: true };
  t.mock.method(globalThis, "fetch", async (url: string, init: RequestInit) => {
    assert.equal(url, path);
    assert.equal(init.method, "PATCH");
    assert.equal(init.mode, "same-origin");
    assert.equal(init.redirect, "error");
    assert.equal(new Headers(init.headers).get("X-Capybara-Request"), "1");
    const body = JSON.parse(String(init.body));
    sent.push(body);
    return Response.json({ ...config, networks: [{ ...dual, ssid: body.newSSID, password: "private" }] });
  });
  const { ssid: newSSID, password } = input;
  assert.deepEqual((await wifiAPI.editWiFi(dual, newSSID))?.networks, [{ ...dual, ssid: newSSID }]);
  await editWiFi(dual, newSSID, "");
  assert.deepEqual((await editWiFi(dual, dual.ssid, password))?.networks, [dual]);
  await editWiFi(dual, newSSID, password);
  assert.deepEqual(sent, [
    { ...dualTarget, newSSID }, { ...dualTarget, newSSID },
    { ...dualTarget, newSSID: dual.ssid, password }, { ...dualTarget, newSSID, password },
  ]);
});

test("改名查重覆盖两个频段, 已有重名热点可仅改密码, 名称按 UTF-8 字节计数", () => {
  const dual = { ...network, secondary: "radio1" };
  const single = config.radios.map(({ id }) => ({ ...network, id: "net_" + id, radio: id, ssid: id }));
  const current = { ...config, networks: [dual, { ...network, id: "old" }, ...single] };
  const check = (name: string) => wiFiEditError(dual, name, input.password, current);
  assert.equal(check(dual.ssid), "");
  assert.match(check("radio0"), /同名/);
  assert.match(check("radio1"), /同名/);
  assert.equal(check("radio2"), "");
  assert.equal(check("网".repeat(10) + "ab"), "");
  assert.match(check("网".repeat(11)), /32/);
  assert.match(wiFiEditError(single[1], dual.ssid, "", current), /同名/);
});

test("个人认证和开放热点可设密码, 其他认证支持改名", () => {
  for (const encryption of ["none", "psk", "psk2+ccmp", "psk-mixed", "sae", "sae-mixed+ccmp"]) {
    assert.equal(canEditWiFiPassword(encryption), true);
    assert.equal(wiFiEditError({ ...network, encryption }, input.ssid, input.password, config), "");
  }
  for (const encryption of ["wpa2", "wep", "owe", "unknown"]) {
    const custom = { ...network, encryption };
    assert.equal(canEditWiFiPassword(encryption), false);
    assert.equal(wiFiEditError(custom, input.ssid, "", config), "");
    assert.match(wiFiEditError(custom, input.ssid, input.password, config), /仅支持修改/);
  }
});

test("综合编辑通过一次同源 PATCH 发送变化字段, 核对原始网卡, 网关和权限", async t => {
  const sent: unknown[] = [];
  const timeout = t.mock.method(AbortSignal, "timeout", () => new AbortController().signal);
  t.mock.method(globalThis, "fetch", async (url: string, init: RequestInit) => {
    assert.equal(url, path);
    assert.equal(init.method, "PATCH");
    assert.equal(init.mode, "same-origin");
    assert.equal(new Headers(init.headers).get("X-Capybara-Request"), "1");
    sent.push(JSON.parse(String(init.body)));
    return Response.json({ ...config, networks: [{ ...network, password: "private" }] });
  });
  const existing = { ...network, gateway: "192.168.240.1", secondary: "radio1", admin: true, connected: 3 };
  const expectedAccess = { gateway: existing.gateway, internet: true, lan: false, admin: true };
  const access = { internet: false, lan: true, admin: false };
  const changes = {
    newSSID: input.ssid, password: input.password, enabled: false, encryption: input.encryption, radios: ["radio1"],
  };
  const draft = { ...changes, expectedRadios: ["radio1"], connected: 12, access: { ...access, expectedAccess: {}, extra: true } };
  assert.deepEqual(await wifiAPI.updateWiFi(existing, draft), config);
  assert.deepEqual(sent, [{ ...dualTarget, update: { ...changes, access: { ...access, expectedAccess } } }]);
  await updateWiFi(existing, {
    newSSID: existing.ssid, password: "", enabled: false, encryption: "psk2", radios: ["radio1", "radio0"],
    access: expectedAccess,
  });
  await updateWiFi(network, { access: { internet: true, lan: false, admin: false } });
  assert.deepEqual(sent.slice(1), [
    { ...dualTarget, update: { enabled: false } },
    { ...singleTarget, update: { access: {
      internet: true, lan: false, admin: false, expectedAccess: { gateway: "", internet: true, lan: false, admin: false },
    } } },
  ]);
  assert.deepEqual(timeout.mock.calls.map(call => call.arguments[0]), [90_000, 90_000, 90_000]);
});

test("综合编辑按最终名称和频段查重, 按认证类型保护密码和加密套件", () => {
  const other = { ...network, id: "other", ssid: "Guest" };
  const current = { ...config, networks: [network, other] };
  const rename = { newSSID: other.ssid };
  const move = { ...rename, radios: ["radio1"] };
  assert.deepEqual(prepareWiFiUpdate(network, move, current), move);
  assert.match(String(prepareWiFiUpdate(network, { ...rename, radios: ["radio0", "radio1"] }, current)), /同名/);
  assert.match(String(prepareWiFiUpdate(network, { radios: ["radio2"] }, current)), /切换频段/);
  const six = { ...network, radio: "radio2", encryption: "sae" };
  assert.match(String(prepareWiFiUpdate(six, { encryption: "psk2" }, current)), /6 GHz/);
  const custom = { ...network, encryption: "wpa2", canToggle: false };
  assert.deepEqual(prepareWiFiUpdate(custom, { newSSID: input.ssid, enabled: false }, current),
    { newSSID: input.ssid, enabled: false });
  const personal = { ...network, encryption: "psk2+ccmp" };
  const password = " ".repeat(8);
  assert.deepEqual(prepareWiFiUpdate(personal, { encryption: "psk2", password }, current), { password });
  assert.deepEqual(prepareWiFiUpdate(personal, { encryption: "sae", password: "" }, current), { encryption: "sae" });
});

test("空变更, 无效字段和受保护的认证或权限在发请求前拦截", async t => {
  const api = t.mock.method(globalThis, "fetch");
  for (const patch of [
    {}, { newSSID: ref.ssid, enabled: true, password: "" }, { newSSID: " " }, { password: "short" },
    { encryption: "none" }, { enabled: 1 }, { radios: [] }, { radios: ["radio0", "radio0"] },
    { access: { internet: false, lan: true } }, { access: null },
  ]) await assert.rejects(updateWiFi(network, patch as WiFiUpdate), { status: 400 });
  const custom = { ...network, encryption: "wpa2", canToggle: false };
  await assert.rejects(updateWiFi(custom, { encryption: "sae", password: input.password }), { status: 400 });
  await assert.rejects(updateWiFi(custom, { access: { internet: true, lan: false, admin: false } }), { status: 400 });
  await assert.rejects(updateWiFi({ ...network, encryption: "none" }, { encryption: "sae" }), { status: 400 });
  await assert.rejects(updateWiFi({ ...network, canChangeBands: false }, { radios: ["radio1"] }), { status: 400 });
  assert.equal(api.mock.callCount(), 0);
});

test("同源 PUT 携带弹窗打开时的权限和网关, 支持旧共享网络迁移", async t => {
  const timeout = t.mock.method(AbortSignal, "timeout", () => new AbortController().signal);
  const sent: unknown[] = [];
  const managed = { ...network, gateway: "192.168.240.1", lan: true, admin: true, secondary: "radio1", connected: 5 };
  t.mock.method(globalThis, "fetch", async (url: string, init: RequestInit) => {
    assert.equal(url, path);
    assert.equal(init.method, "PUT");
    assert.equal(init.mode, "same-origin");
    const headers = new Headers(init.headers);
    assert.equal(headers.get("X-Capybara-Request"), "1");
    assert.equal(headers.get("Content-Type"), "application/json");
    const body = JSON.parse(String(init.body));
    sent.push(body);
    return Response.json({ ...config, networks: [{ ...managed, ...body }] });
  });
  for (const internet of [false, true]) {
    for (const lan of [false, true]) {
      for (const admin of [false, true]) {
        const result = await wifiAPI.setWiFiAccess(internet ? network : managed, internet, lan, admin);
        const expectedAccess = internet
          ? { gateway: "", internet: true, lan: false, admin: false }
          : { gateway: managed.gateway, internet: true, lan: true, admin: true };
        assert.deepEqual(sent.at(-1), { ...(internet ? singleTarget : dualTarget), internet, lan, admin, expectedAccess });
        assert.deepEqual(result?.networks, [{ ...managed, internet, lan, admin }]);
      }
    }
  }
  assert.deepEqual(timeout.mock.calls.map(call => call.arguments[0]), Array(8).fill(90_000));
});

test("双频新增发送有序 radio 数组, PATCH 分别提交原网卡和目标网卡", async t => {
  const sent: unknown[] = [];
  const timeout = t.mock.method(AbortSignal, "timeout", () => new AbortController().signal);
  const dual = { ...network, secondary: "radio1", connected: 2 };
  const result = { ...config, networks: [dual] };
  t.mock.method(globalThis, "fetch", async (url: string, init: RequestInit) => {
    assert.equal(url, path);
    assert.equal(init.mode, "same-origin");
    assert.equal(init.redirect, "error");
    const headers = new Headers(init.headers);
    assert.equal(headers.get("X-Capybara-Request"), "1");
    assert.equal(headers.get("Content-Type"), "application/json");
    sent.push([init.method, JSON.parse(String(init.body))]);
    return Response.json(result);
  });
  const radios = ["radio0", "radio1"];
  assert.deepEqual(await addWiFi({ ...input, secondary: "radio1", admin: true }), result);
  assert.deepEqual(await wifiAPI.setWiFiBands(dual, ["radio1"]), result);
  assert.deepEqual(await setWiFiBands(network, radios), result);
  assert.deepEqual(sent, [
    ["POST", { ...input, radio: radios, lan: false, admin: true }],
    ["PATCH", { ...dualTarget, radios: ["radio1"] }],
    ["PATCH", { ...singleTarget, radios }],
  ]);
  assert.deepEqual(timeout.mock.calls.map(call => call.arguments[0]), [60_000, 60_000, 60_000]);
});

test("双频只接受 2.4 GHz 和 5 GHz 组合, 查重覆盖主辅无线设备并排除自身", () => {
  const paired: WiFiConfig = {
    radios: [...config.radios, { id: "radio3", band: "5g", disabled: false }],
    networks: [{ ...network, secondary: "radio1" }],
  };
  const both = ["radio0", "radio1"];
  assert.equal(wiFiBandError(both, paired, ref.ssid, ref.id), "");
  assert.equal(wiFiBandError(["radio1", "radio0"], paired, "Guest"), "");
  assert.equal(wiFiBandError(["radio3"], paired, ref.ssid), "");
  assert.equal(wiFiError({ ...input, secondary: "radio1" }, paired), "");
  assert.match(wiFiError({ ...input, radio: "radio1", ssid: ref.ssid }, paired), /同名/);
  assert.match(wiFiError({ ...input, radio: "radio1", secondary: "radio0", ssid: ref.ssid }, config), /同名/);
  assert.match(wiFiBandError(["radio1", "radio3"], paired, "Guest"), /双频/);
  assert.match(wiFiBandError(["radio2"], paired, ref.ssid, ref.id), /切换/);
  assert.match(wiFiError({ ...input, secondary: "radio2" }, paired), /双频/);
  assert.match(wiFiError({ ...input, secondary: "missing" }, paired), /无线设备/);
  paired.networks.push({ ...network, id: "other", radio: "radio3" });
  assert.match(wiFiBandError(["radio0", "radio3"], paired, ref.ssid, ref.id), /同名/);
});

test("SSID 按 UTF-8 字节计数, 同一无线设备名称唯一, 6 GHz 使用 SAE", () => {
  const check = (patch: Partial<WiFiInput>) => wiFiError({ ...input, ...patch }, config);
  assert.equal(check({ ssid: "网".repeat(10) + "ab", password: "~".repeat(63) }), "");
  assert.equal(check({ ssid: "📶".repeat(8), password: "12345678", encryption: "psk2" }), "");
  assert.match(check({ ssid: "网".repeat(11) }), /32/);
  assert.match(check({ ssid: "Home" }), /同名/);
  assert.equal(check({ ssid: "Home", radio: "radio1" }), "");
  assert.match(check({ radio: "missing" }), /无线设备/);
  assert.match(check({ radio: "radio2" }), /WPA3/);
  assert.match(check({ radio: "radio2", encryption: "psk2" }), /WPA3/);
  assert.equal(check({ radio: "radio2", encryption: "sae" }), "");
});

test("校验标识, SSID, 密码, 加密方式和访问权限, 本地拦截无效写入", async t => {
  const api = t.mock.method(globalThis, "fetch");
  const names = ["", " 　", "line\n", "x\u0085", "a\ud800", "a".repeat(33)].map(ssid => ({ ssid }));
  for (const patch of [
    ...names, { enabled: null }, { enabled: "false" }, { radio: "radio-1" }, { encryption: "none" }, { internet: 0 }, { lan: "false" }, { admin: 1 },
    { secondary: "radio0" }, { secondary: "" }, { secondary: "radio.1" },
    ...["a".repeat(7), "a".repeat(64), "abc~123\t", "12345678\x7f", "1234567中"].map(password => ({ password })),
  ]) {
    const value = { ...input, ...patch } as WiFiInput;
    assert.ok(wiFiError(value, config));
    if ("admin" in patch) assert.equal(wiFiError(value, config), "请选择是否允许访问管理页");
    await assert.rejects(addWiFi(value), SessionError);
  }
  for (const patch of [...names, { id: "wifi.0" }, { radio: "@wifi[0]" }, { id: "" }, { revision: "" }, { revision: "stale" }]) {
    await assert.rejects(editWiFi({ ...ref, ...patch }, input.ssid), SessionError);
    await assert.rejects(deleteWiFi({ ...ref, ...patch }), SessionError);
    await assert.rejects(setWiFiAccess({ ...network, ...patch }, false, false, false), SessionError);
    await assert.rejects(setWiFiEnabled({ ...ref, ...patch }, true), SessionError);
    await assert.rejects(setWiFiBands({ ...ref, ...patch }, ["radio1"]), SessionError);
  }
  for (const secondary of ["", "radio0", "radio-1", null as unknown as string]) {
    const invalid = { ...network, secondary };
    await assert.rejects(deleteWiFi(invalid), { status: 400 });
    await assert.rejects(editWiFi(invalid, input.ssid), { status: 400 });
    await assert.rejects(updateWiFi(invalid, { enabled: false }), { status: 400 });
    await assert.rejects(setWiFiAccess(invalid, false, false, false), { status: 400 });
    await assert.rejects(setWiFiEnabled(invalid, false), { status: 400 });
    await assert.rejects(setWiFiBands(invalid, ["radio1"]), { status: 400 });
  }
  for (const { ssid } of names) {
    assert.ok(wiFiEditError(network, ssid, "", config));
    await assert.rejects(editWiFi(ref, ssid), SessionError);
  }
  for (const password of ["a".repeat(7), "a".repeat(64), "abc~123\t", "1234567中", null as unknown as string]) {
    assert.ok(wiFiEditError(network, ref.ssid, password, config));
    await assert.rejects(editWiFi(ref, ref.ssid, password), SessionError);
  }
  for (const radios of [[], [""], ["x-y"], ["radio0", "radio0"], ["radio0", "radio1", "radio2"]]) {
    assert.ok(wiFiBandError(radios, config, input.ssid));
    await assert.rejects(setWiFiBands(ref, radios), SessionError);
  }
  for (const enabled of [undefined, null, "false", 0, 1]) {
    await assert.rejects(setWiFiEnabled(ref, enabled as unknown as boolean), SessionError);
  }
  const invalid = null as unknown as boolean;
  await assert.rejects(setWiFiAccess(network, invalid, false, false), SessionError);
  await assert.rejects(setWiFiAccess(network, false, invalid, false), SessionError);
  await assert.rejects(setWiFiAccess(network, false, false, invalid), SessionError);
  assert.equal(api.mock.callCount(), 0);
});

test("加载和写入响应都校验无线设备及网络结构", async t => {
  const api = t.mock.method(globalThis, "fetch");
  for (const data of [
    null, {}, { ...config, networks: null }, { ...config, radios: [{ ...config.radios[0], disabled: 0 }] },
    ...[{ id: "bad.id" }, { revision: undefined }, { revision: "stale" }, { radio: "" }, { ssid: "" }, { encryption: null }, { disabled: null },
      { canToggle: undefined }, { internet: "false" }, { canChangeBands: 0 }, { secondary: "radio0" },
      { secondary: "radio.1" }, { connected: -1 }, { connected: "2" }, { connected: 1.5 }, { connected: 2 ** 53 },
      { lan: "false" }, { admin: "true" }, { adminInherited: "true" },
      { gateway: null }, { gateway: "192.168.256.1" }, { gateway: "10.0.0.1/24" },
      { gateway: "192.168.1" }, { gateway: "192.168.01.1" }, { gateway: "::1" },
    ].map(patch => ({ ...config, networks: [{ ...network, ...patch }] })),
  ]) {
    api.mock.mockImplementation(() => Response.json(data));
    await assert.rejects(loadWiFi(), SessionError);
    await assert.rejects(setWiFiEnabled(ref, false), SessionError);
    await assert.rejects(addWiFi(input), SessionError);
  }
});

test("WiFi 接口处理会话过期和配置冲突, 使用本地错误提示", async t => {
  const api = t.mock.method(globalThis, "fetch", async () => new Response(null, { status: 401 }));
  assert.equal(await loadWiFi(), null);
  assert.equal(await addWiFi(input), null);
  assert.equal(await editWiFi(ref, input.ssid), null);
  assert.equal(await updateWiFi(network, { newSSID: input.ssid }), null);
  assert.equal(await deleteWiFi(ref), null);
  assert.equal(await setWiFiEnabled(ref, false), null);
  assert.equal(await setWiFiAccess(network, true, false, false), null);
  assert.equal(await setWiFiBands(ref, ["radio1"]), null);
  api.mock.mockImplementation(() => new Response(null, { status: 409, headers: { "X-Request-ID": "0123456789abcdef" } }));
  await assert.rejects(deleteWiFi(network), err => err instanceof SessionError && err.status === 409
    && /已取消删除.*0123456789abcdef/.test(message(err)));
  for (const change of [
    () => editWiFi(ref, input.ssid), () => updateWiFi(network, { enabled: false }),
    () => setWiFiAccess(network, false, false, false), () => setWiFiBands(ref, ["radio1"]),
    () => setWiFiEnabled(ref, false),
  ]) {
    await assert.rejects(change(), err => err instanceof SessionError && err.status === 409
      && /配置冲突.*修改已取消.*0123456789abcdef/.test(message(err)));
  }
  for (const [status, reason] of [[400, /配置无效/], [409, /同名网络.*无线设备状态.*局域网配置/], [422, /独立网段/], [424, /等待恢复.*自动重试/], [500, /回滚失败/], [503, /暂时失败/]] as const) {
    api.mock.mockImplementation(() => new Response("internal detail", { status }));
    await assert.rejects(addWiFi(input), err => err instanceof SessionError && err.status === status
      && reason.test(message(err)) && !message(err).includes("internal detail"));
  }
});
