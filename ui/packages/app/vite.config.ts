import { createRequire } from "node:module"
import { fileURLToPath } from "node:url"

import { sentryVitePlugin } from "@sentry/vite-plugin"
import tailwindcss from "@tailwindcss/vite"
import { defineConfig, type Plugin, type PluginOption, type UserConfig } from "vite"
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

const sentry =
  process.env.SENTRY_AUTH_TOKEN && process.env.SENTRY_ORG && process.env.SENTRY_PROJECT
    ? sentryVitePlugin({
        authToken: process.env.SENTRY_AUTH_TOKEN,
        org: process.env.SENTRY_ORG,
        project: process.env.SENTRY_PROJECT,
        telemetry: false,
        release: {
          name: process.env.SENTRY_RELEASE ?? process.env.VITE_SENTRY_RELEASE,
        },
        sourcemaps: {
          assets: "./dist/**",
          filesToDeleteAfterUpload: "./dist/**/*.map",
        },
      })
    : false

// Embedded web builds skip sourcemaps by default (~58 MB saved); set PINECODE_SOURCEMAP=1 (or Sentry upload env) to emit them.
const build: UserConfig["build"] = {
  assetsDir: "_assets",
  target: "esnext",
  sourcemap: process.env.PINECODE_SOURCEMAP === "1" || Boolean(sentry),
}

export default defineConfig({
  plugins: [basePath, bundleNestedWorkerDeps, ...tailwind, solid(), sentry] as PluginOption[],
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
      },
    },
  },
  build,
})
