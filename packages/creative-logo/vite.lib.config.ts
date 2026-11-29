import path from "node:path";
import { defineConfig } from "vite";

/**
 * 正式组件包 @mfetch/creative-logo 的独立构建配置（100% 框架无关，零 Vue / Demo 依赖）
 */
export default defineConfig({
  build: {
    outDir: "dist-pkg/dist",
    emptyOutDir: true,
    target: "es2022",
    sourcemap: false,
    lib: {
      entry: path.resolve(import.meta.dirname, "src/index.ts"),
      formats: ["es"],
      fileName: () => "index.js",
    },
    rollupOptions: {
      external: ["vue", "react", "react-dom"],
    },
  },
});
