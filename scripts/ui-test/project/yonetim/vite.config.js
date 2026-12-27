import react from "@vitejs/plugin-react";
import { defineConfig } from "vite";

// ESKI=1: for /eski, without a source map, as Vite builds by itself.
const eski = !!process.env.ESKI;
export default defineConfig({ plugins: [react()], base: eski ? "/eski/" : "/yonetim/", build: { sourcemap: !eski } });
