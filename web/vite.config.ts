import { defineConfig } from "vite";
export default defineConfig({
  build: {
    outDir: "../internal/dashboard/assets",
    emptyOutDir: true,
    assetsDir: "static",
    assetsInlineLimit: 0,
  },
});
