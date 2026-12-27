import { defineConfig } from "vite";
import vue from "@vitejs/plugin-vue";

export default defineConfig({
  plugins: [vue()],
  build: { sourcemap: true },
  server: {
    port: 5173,
    strictPort: true,
    // Also reachable from Docker: Rıhtım's gateway sends the browser here while this runs.
    host: true,
    // For http://localhost:5173 itself; through the gateway (localhost:8180) these are not used.
    proxy: { "/api": "http://localhost:8180", "/mail": "http://localhost:8180" },
  },
});
