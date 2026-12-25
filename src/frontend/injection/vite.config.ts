import { fileURLToPath } from "node:url";
import { defineConfig } from "vite";

const injectionDirectory = new URL("./", import.meta.url);

export default defineConfig({
  build: {
    outDir: fileURLToPath(new URL("dist/", injectionDirectory)),
    emptyOutDir: true,
    lib: {
      entry: fileURLToPath(new URL("index.ts", injectionDirectory)),
      name: "CodexPromptEnhancer",
      formats: ["iife"],
      fileName: () => "codex.js",
    },
  },
});
