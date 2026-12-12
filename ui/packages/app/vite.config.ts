import { createRequire } from "node:module"
import { fileURLToPath } from "node:url"

import tailwindcss from "@tailwindcss/vite"
import { visualizer } from "rollup-plugin-visualizer"
import Icons from "unplugin-icons/vite"
import { defineConfig, type Plugin, type PluginOption, type UserConfig } from "vite"
import Inspect from "vite-plugin-inspect"
import solid from "vite-plugin-solid"

// The app is built for the root by default; `vite build --base=/opencode/` serves it under that path. A base without
// its trailing slash would reach `import.meta.env.BASE_URL` as is and glue paths onto it.
const basePath: Plugin = {
  name: "opencode-app:base-path",
  config(config) {
    if (config.base?.startsWith("/") && !config.base.endsWith("/")) return { base: `${config.base}/` }
  },
}

// The markdown worker imports these directly, so they are served unbundled to keep worker startup stable.
const workerDeps = ["@pierre/highlights", "marked"]

/** @type {import("rolldown").Plugin} */
const bundleNestedWorkerDeps = {
  name: "opencode-app:bundle-nested-worker-deps",
  resolveId(id: string, importer: string | undefined) {
    if (!importer || !importer.includes("node_modules")) return
    if (!workerDeps.some((dep) => id === dep || id.startsWith(`${dep}/`))) return

    try {
      return createRequire(importer).resolve(id)
    } catch {
      return
    }
  },
}

// Tailwind 4.3.3 expects a server that Vite's bundled dev hook does not provide.
const tailwind = tailwindcss() as PluginOption[]
const tailwindGenerate = tailwind.find((plugin) => plugin && (plugin as Plugin).name === "@tailwindcss/vite:generate:serve") as
  | (Plugin & { hotUpdate?: (context: { server?: unknown }) => unknown })
  | undefined
const tailwindHotUpdate = tailwindGenerate?.hotUpdate

if (tailwindGenerate && typeof tailwindHotUpdate === "function") {
  tailwindGenerate.hotUpdate = function (context) {
    if (!context.server) return
    return tailwindHotUpdate.call(this, context)
  }
}

// Embedded web builds skip sourcemaps by default (~58 MB saved); set PINECODE_SOURCEMAP=1 to emit them.
const build: UserConfig["build"] = {
  assetsDir: "_assets",
  target: "esnext",
  sourcemap: process.env.PINECODE_SOURCEMAP === "1",
}

export default defineConfig({
  plugins: [
    basePath,
    bundleNestedWorkerDeps,
    ...tailwind,
    Icons({ compiler: "solid", autoInstall: false }),
    solid(),
    ...(process.env.INSPECT === "1" ? [Inspect()] : []),
    ...(process.env.ANALYZE === "1"
      ? [
          visualizer({
            filename: ".analyze/bundle-stats.html",
            template: "treemap",
            gzipSize: true,
            brotliSize: true,
            open: false,
          }),
        ]
      : []),
  ] as PluginOption[],
  resolve: {
    alias: { "@": fileURLToPath(new URL("./src", import.meta.url)) },
  },
  define: {
    // Feature gating reads this; one channel is enough for a self-hosted web app.
    "import.meta.env.VITE_OPENCODE_CHANNEL": JSON.stringify(process.env.OPENCODE_CHANNEL ?? "dev"),
  },
  worker: { format: "es" },
  optimizeDeps: { exclude: [...workerDeps] },
  server: {
    host: "127.0.0.1",
    allowedHosts: true,
    port: 3000,
    // The browser only ever talks to the dev server. /api is reverse-proxied to the Go backend, the way the built app
    // reaches it behind one origin, so a request is never cross-origin and CORS never enters the picture.
    proxy: {
      "/api": {
        target: process.env.PINECODE_BACKEND ?? "http://127.0.0.1:4007",
        changeOrigin: false,
        ws: true,
      },
    },
  },
  build,
})
