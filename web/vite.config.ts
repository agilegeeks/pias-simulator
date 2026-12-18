import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";

// Interfata este servita static de procesul administrativ, sub /ui/.
export default defineConfig({
  base: "/ui/",
  plugins: [react()],
  build: { outDir: "dist", sourcemap: false, target: "es2022" },
});
