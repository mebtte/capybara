// 采用有地区旗的二字母代码, 避免把 Intl 同样支持的历史代码和宏观区域当成节点地区.
export const regionCodes: readonly string[] = (
  "AC AD AE AF AG AI AL AM AO AQ AR AS AT AU AW AX AZ BA BB BD BE BF BG BH BI BJ BL BM BN BO BQ BR BS BT BV BW BY BZ " +
  "CA CC CD CF CG CH CI CK CL CM CN CO CP CQ CR CU CV CW CX CY CZ DE DG DJ DK DM DO DZ EA EC EE EG EH ER ES ET EU " +
  "FI FJ FK FM FO FR GA GB GD GE GF GG GH GI GL GM GN GP GQ GR GS GT GU GW GY HK HM HN HR HT HU IC ID IE IL IM IN IO IQ IR IS IT " +
  "JE JM JO JP KE KG KH KI KM KN KP KR KW KY KZ LA LB LC LI LK LR LS LT LU LV LY MA MC MD ME MF MG MH MK ML MM MN MO MP MQ MR MS MT MU MV MW MX MY MZ " +
  "NA NC NE NF NG NI NL NO NP NR NU NZ OM PA PE PF PG PH PK PL PM PN PR PS PT PW PY QA RE RO RS RU RW SA SB SC SD SE SG SH SI SJ SK SL SM SN SO SR SS ST SV SX SY SZ " +
  "TA TC TD TF TG TH TJ TK TL TM TN TO TR TT TV TW TZ UA UG UM UN US UY UZ VA VC VE VG VI VN VU WF WS XK YE YT ZA ZM ZW"
).split(" ");
const codes = new Set(regionCodes);

const chinese = new Intl.DisplayNames("zh-Hans", { type: "region", style: "short", fallback: "none" });

export function regionName(code: string) {
  return codes.has(code) ? chinese.of(code) ?? code : "未知地区";
}

// 在浏览器的简体, 繁体和英文地区名之外, 兼容订阅中常用的城市和别名.
const aliases: Record<string, string> = {
  CN: "中国大陆|中國大陸|北京|上海|广州|廣州|深圳|杭州|Beijing|Shanghai|Shenzhen|Guangzhou",
  HK: "中国香港|中國香港|Hong Kong|HongKong|HKG|九龙|九龍",
  MO: "中国澳门|中國澳門|Macau|Macao|MFM",
  TW: "中国台湾|中國台灣|中國臺灣|臺灣|台北|臺北|新北|高雄|台中|Taipei|TPE",
  JP: "东京|東京|大阪|福冈|福岡|名古屋|Tokyo|Osaka|JPN|NRT|HND",
  SG: "狮城|獅城|新国|新國|星加坡|SGP|SIN",
  KR: "韓國|南韩|首尔|首爾|釜山|Korea|Seoul|Busan|KOR|ICN",
  US: "美西|美东|美東|加州|硅谷|矽谷|洛杉矶|洛杉磯|旧金山|舊金山|西雅图|西雅圖|纽约|紐約|芝加哥|达拉斯|圣何塞|" +
    "USA|Los Angeles|San Francisco|Seattle|New York|Chicago|Dallas|San Jose|LAX|SFO|NYC",
  CA: "多伦多|多倫多|温哥华|溫哥華|蒙特利尔|Toronto|Vancouver|Montreal",
  GB: "伦敦|倫敦|London|Britain|UK",
  AU: "澳洲|悉尼|雪梨|墨尔本|墨爾本|Sydney|Melbourne",
  DE: "法兰克福|法蘭克福|柏林|Frankfurt|Berlin",
  FR: "巴黎|Paris", NL: "阿姆斯特丹|Amsterdam", RU: "莫斯科|Moscow",
  MY: "大马|大馬|吉隆坡|Kuala Lumpur", TH: "曼谷|Bangkok", IN: "孟买|孟買|Mumbai",
  ID: "印尼|雅加达|Jakarta", VN: "胡志明|河内|Hanoi", PH: "马尼拉|Manila",
  AE: "阿联酋|迪拜|杜拜|UAE|Dubai", TR: "伊斯坦布尔|Turkey|Istanbul",
};

function normalize(name: string) {
  return name.toUpperCase().replace(/[\s_-]+/g, " ");
}

function regionNames() {
  const labels = new Map<string, string>();
  const locales = [chinese, new Intl.DisplayNames("zh-Hant", { type: "region", style: "short" }),
    new Intl.DisplayNames("en", { type: "region" })];
  for (const code of codes) {
    const entries = [...locales.map(locale => locale.of(code)), ...(aliases[code]?.split("|") ?? [])];
    for (const label of entries) {
      if (label && label !== code) labels.set(normalize(label.normalize("NFKC")), code);
    }
  }
  // 同一位置优先使用最长的地名, 例如 "印度尼西亚" 和 "中国香港". 英文名按完整单词匹配.
  const alternatives = [...labels.keys()].sort((a, b) => b.length - a.length).map(name => {
    const literal = name.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
    return /[A-Z]/.test(name) ? "(?<![A-Z])" + literal + "(?![A-Z])" : literal;
  });
  const pattern = new RegExp(alternatives.join("|"), "u");
  return (name: string) => labels.get(normalize(name).match(pattern)?.[0] ?? "");
}

const flag = /\p{Regional_Indicator}{2}\uFE0F?/u;

function flagCode(name: string) {
  const emoji = name.match(flag)?.[0];
  if (!emoji) return;
  const offset = 0x1f1e6 - 65;
  const code = String.fromCharCode(emoji.codePointAt(0)! - offset, emoji.codePointAt(2)! - offset);
  return codes.has(code) ? code : undefined;
}

let byName: ReturnType<typeof regionNames> | undefined;

// 订阅自带的地区旗优先. 最后识别独立代码, 跳过常见的协议, 媒体和流量标记.
export function nodeRegion(name: string): string | undefined {
  const explicit = flagCode(name);
  if (explicit) return explicit;
  const text = name.normalize("NFKC").replace(/\bCN2\b|中[国國](?:电信|電信|移动|移動|联通|聯通)|\d\s*GB\b/gi, " ");
  byName ??= regionNames();
  const region = byName(text);
  if (region) return region;
  for (const [, token] of text.matchAll(/(?<![a-z])([a-z]{2})(?![a-z])/gi)) {
    const code = token.toUpperCase();
    if (!codes.has(code)) continue;
    if (/^(AI|MS|NF|SS|TV|WS)$/.test(code) && !new RegExp("^\\s*\\[?" + code + "(?:\\]|[- ]?\\d|$)").test(text)) continue;
    if (token === code || /^(HK|MO|TW|JP|SG|KR)$/.test(code) || /^\s*[a-z]{2}(?:\s*\d|[-_/|]|$)/i.test(text)) return code;
  }
}

// 只处理展示文案, 保存成员时继续使用订阅返回的完整名称.
export function withoutRegionFlag(name: string) {
  const code = flagCode(name);
  if (!code) return name;
  return name.replace(flag, "").trim() || regionName(code);
}
