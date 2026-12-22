import { icons } from "@iconify-json/circle-flags";
import type { Plugin } from "vite";
import { regionCodes } from "../src/proxy/region.ts";

// 开发和部署共用一份同源 SVG, 只打包可识别的地区. 许可见 public/circle-flags-LICENSE.txt.
export function nodeFlags(): Plugin {
  const fileName = "node-flags.svg";
  const symbols = regionCodes.map(code => {
    const key = code.toLowerCase();
    const icon = icons.icons[icons.aliases?.[key]?.parent ?? key];
    if (!icon) throw new Error("缺少地区图标 " + code);
    // 每个图标的蒙版和引用都带上地区前缀, 避免合并后相互覆盖.
    const body = icon.body.replace(/(id="|href="#|url\(#)([^")]+)/g, "$1" + code + "-$2");
    return `<symbol id="${code}" viewBox="0 0 ${icons.width} ${icons.height}">${body}</symbol>`;
  });
  const source = '<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink">' + symbols.join("") + '</svg>';
  return {
    name: "node-flags",
    configureServer(server) {
      server.middlewares.use("/" + fileName, (_req, res) => {
        res.setHeader("Content-Type", "image/svg+xml");
        res.end(source);
      });
    },
    generateBundle() {
      this.emitFile({ type: "asset", fileName, source });
    },
  };
}
