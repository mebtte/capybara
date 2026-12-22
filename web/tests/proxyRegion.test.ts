import { strict as assert } from "node:assert";
import { test } from "node:test";
import { nodeRegion, regionCodes, regionName, withoutRegionFlag } from "../src/proxy/region.ts";

test("节点名称中的地区旗优先, 仅在显示时去掉一枚旗帜", () => {
  const name = "🇭🇰 东京 🇯🇵";
  assert.equal(nodeRegion(name), "HK");
  assert.equal(withoutRegionFlag(name), "东京 🇯🇵");
  assert.equal(withoutRegionFlag("香港 🇭🇰"), "香港");
  assert.equal(withoutRegionFlag("🇲🇴"), "澳门");
  assert.equal(withoutRegionFlag("⚡ HK 01"), "⚡ HK 01");
  assert.equal(withoutRegionFlag("🇿🇿 未知"), "🇿🇿 未知");
});

test("所有地区码和旗帜一一对应, 简繁中文和英文地名按完整名称识别", () => {
  const locales = ["zh-Hans", "zh-Hant", "en"].map(locale =>
    new Intl.DisplayNames(locale, { type: "region", fallback: "none" }));
  assert.equal(new Set(regionCodes).size, 259);
  for (const code of regionCodes) {
    assert.equal(nodeRegion(code), code);
    const flag = String.fromCodePoint(...[...code].map(c => 0x1f1e6 + c.charCodeAt(0) - 65));
    assert.equal(nodeRegion(flag), code);
    assert.equal(withoutRegionFlag(flag), regionName(code));
    for (const locale of locales) {
      const label = locale.of(code);
      if (label) assert.equal(nodeRegion(label), code, label);
    }
  }
});

test("常见节点名支持别名, 城市, 地区代码和数字组合", () => {
  for (const [label, expected] of Object.entries({
    "IEPL | 香港 01": "HK", "中國香港": "HK", "[hk] 1x": "HK", HK01: "HK", "HK-东京": "JP",
    "中国澳门": "MO", Macau: "MO", "中國臺灣": "TW", "臺北 03": "TW",
    "🇺🇸 美国西部": "US", "Los Angeles": "US", "JP-US": "JP", "東京": "JP", "大阪 1x": "JP",
    "美国 02 | WS": "US", "中国移动隧道 日本 01": "JP", "CN2 GIA | DE": "DE",
    "新加坡": "SG", "狮城": "SG", "ＳＧ２": "SG", "UK 01": "GB", "vn-02": "VN",
    "首爾": "KR", "印度尼西亚": "ID", "south_korea": "KR", "Hong-Kong": "HK",
  })) assert.equal(nodeRegion(label), expected, label);
});

test("订阅提示, 线路标识, 无效地区旗和普通单词使用未知地区", () => {
  for (const name of ["", "🇿🇿", "机场 01", "剩余流量 65 GB / 120 GB", "距离到期还剩 8 天",
    "IEPL CN2 GIA", "Netflix | NF | TV | AI", "SS / WS / TLS", "Cloudflare",
    "in transit", "Contact us", "hkgeneric", "TokyoServer", "192.0.2.1"]) {
    assert.equal(nodeRegion(name), undefined, name);
  }
});
