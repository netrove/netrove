import { defineConfig } from "vitest/config";
import react from "@vitejs/plugin-react";

// The build goes to ../dist, which web/embed.go embeds into the netrove
// binary. `npm run dev` proxies the API to a controller started with
// `make run` (plain HTTP on 127.0.0.1:8080), or to NETROVE_DEV_API, e.g.
// https://localhost:8443 for scripts/start.sh (self-signed certificate).
export default defineConfig({
  plugins: [react()],
  build: {
    outDir: "../dist",
    emptyOutDir: true,
    sourcemap: false,
    chunkSizeWarningLimit: 1024,
  },
  server: {
    proxy: {
      "/api": { target: process.env.NETROVE_DEV_API ?? "http://127.0.0.1:8080", changeOrigin: true, secure: false },
    },
  },
  test: {
    environment: "jsdom",
  },
});
