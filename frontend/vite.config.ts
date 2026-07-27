import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";

export default defineConfig({
  plugins: [react()],
  server: {
    port: 5173,
    // The API base URL comes from VITE_API_BASE_URL, so no dev proxy is needed.
    // Keep this origin in the backend's CORS_ALLOWED_ORIGINS.
    strictPort: true,
  },
  build: {
    outDir: "dist",
    sourcemap: true,
  },
});
