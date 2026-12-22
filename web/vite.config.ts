import tailwindcss from "@tailwindcss/vite";
import react from "@vitejs/plugin-react";
import { defineConfig } from "vite";
import { nodeFlags } from "./dev/nodeFlags";

export default defineConfig(({ command, mode }) => {
  const simulate = command === "serve" && mode === "wifi";
  return {
    // UTM 端口转发可能重置并发连接. 开发部署将脚本合并, 避免登录后同时请求多个依赖.
    build: mode === "utm" ? { rolldownOptions: { output: { codeSplitting: false } } } : undefined,
    plugins: [
      react(), tailwindcss(), nodeFlags(),
      // 模拟入口仅由开发服务器提供, 使用独立端口和本地数据源.
      simulate && {
        name: "wifi-simulator",
        transformIndexHtml: (html: string) => html.replace("/src/main.tsx", "/dev/wifi.tsx"),
      },
    ],
    server: {
      host: "127.0.0.1",
      port: simulate ? 5174 : 5173,
      strictPort: simulate,
      proxy: simulate ? undefined : {
        "/api": { target: "http://127.0.0.1:8080", changeOrigin: false },
      },
    },
  };
});
