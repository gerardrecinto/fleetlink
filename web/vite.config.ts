import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";

// base "./" so the build works from any path, including GitHub Pages project sites.
export default defineConfig({ base: "./", plugins: [react()], build: { outDir: "dist" } });
