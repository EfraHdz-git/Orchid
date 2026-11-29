import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";

// Built into the hub binary (go:embed): output goes to internal/hub/console/dist,
// served at /console/. No inline scripts (the hub's CSP forbids them).
export default defineConfig({
  base: "/console/",
  plugins: [react()],
  build: {
    outDir: "../../internal/hub/console/dist",
    emptyOutDir: true,
    sourcemap: false,
    modulePreload: { polyfill: false },
    assetsInlineLimit: 0,
  },
  server: { proxy: { "/api": "https://owlid.codetrend.com" } },
});
