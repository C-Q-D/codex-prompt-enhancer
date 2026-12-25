import { fileURLToPath } from "node:url";
import base from "../../src/frontend/vite.config.ts";

const fromHere = (path) => fileURLToPath(new URL(path, import.meta.url));

export default {
  ...base,
  root: fromHere("./"),
  cacheDir: process.env.M04_PROBE_CACHE,
  resolve: {
    alias: {
      vue: fromHere("../../src/frontend/node_modules/vue/dist/vue.runtime.esm-bundler.js"),
      "@wailsio/runtime": fromHere("../../src/frontend/node_modules/@wailsio/runtime/dist/index.js"),
    },
  },
};
