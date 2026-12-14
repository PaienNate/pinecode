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

// PineCode locks every code highlighter to `@pierre/highlights` (its own 179 KB WASM lexer covering
// 80+ languages) plus the custom `OpenCodeTheme`:
//   - Diff & file viewers: `packages/session-ui/src/pierre/{index,worker}.ts` (`preferredHighlighter: "highlights"`)
//   - Markdown code blocks: `packages/ui/src/context/marked-parser.tsx` & `markdown.worker.ts`
//   - SSH file editor: `packages/app/src/ssh/route.tsx`
//
// `@pierre/diffs` still contains a runtime `else` branch with dynamic imports for Shiki
// (`shiki/langs`, `shiki/core`, `shiki/wasm`, `shiki/engine/*`, `shiki/textmate`, and
// `@pierre/theming/themes`). Because Vite cannot prove `preferredHighlighter` is always
// `"highlights"`, it previously emitted TWO full copies of all ~165 Shiki grammars + 75 TextMate
// themes + Oniguruma WASM (~13 MB / ~400 files across main + `?worker&url` builds) into `ui/dist`,
// which Go then embeds into the single binary via `//go:embed all:dist`.
//
// Stubbing those unreachable Shiki modules in both the main build and the worker sub-build keeps
// the embedded binary lean without patching `node_modules`. If a future feature ever needs Shiki
// (`preferredHighlighter: "shiki-js"` / `"shiki-wasm"`), remove `stubUnusedShiki` from `plugins`
// and `worker.plugins` below; calling into Shiki while stubbed throws a clear error immediately.
const SHIKI_STUB_ERROR =
  'Shiki is stubbed out in PineCode web builds because all highlighters use @pierre/highlights (see stubUnusedShiki in ui/packages/app/vite.config.ts).'

const SHIKI_STUBS: Record<string, string> = {
  "shiki/langs": "export const bundledLanguages = {};\n",
  "shiki/wasm": "export default {};\n",
  "shiki/engine/oniguruma": `export const createOnigurumaEngine = () => { throw new Error(${JSON.stringify(SHIKI_STUB_ERROR)}); };\n`,
  "shiki/engine/javascript": `export const createJavaScriptRegexEngine = () => { throw new Error(${JSON.stringify(SHIKI_STUB_ERROR)}); };\n`,
  "shiki/core": [
    `export const createCssVariablesTheme = () => { throw new Error(${JSON.stringify(SHIKI_STUB_ERROR)}); };`,
    `export const createHighlighterCore = () => { throw new Error(${JSON.stringify(SHIKI_STUB_ERROR)}); };`,
    `export const normalizeTheme = () => { throw new Error(${JSON.stringify(SHIKI_STUB_ERROR)}); };`,
  ].join("\n"),
  "shiki/textmate": "export const EncodedTokenMetadata = {};\nexport const INITIAL = null;\n",
  "@pierre/theming/themes": "export const themes = { getTheme: () => undefined };\n",
}

const SHIKI_STUB_PREFIX = "\0pinecode-shiki-stub:"

function createStubUnusedShikiPlugin(): Plugin {
  return {
    name: "pinecode-app:stub-unused-shiki",
    enforce: "pre",
    resolveId(id) {
      if (Object.hasOwn(SHIKI_STUBS, id)) return `${SHIKI_STUB_PREFIX}${id}`
    },
    load(id) {
      if (id.startsWith(SHIKI_STUB_PREFIX)) return SHIKI_STUBS[id.slice(SHIKI_STUB_PREFIX.length)]
    },
  }
}

const stubUnusedShiki = createStubUnusedShikiPlugin()

// Embedded web builds skip sourcemaps by default (~58 MB saved); set PINECODE_SOURCEMAP=1 to emit them.
const build: UserConfig["build"] = {
  assetsDir: "_assets",
  target: "esnext",
  sourcemap: process.env.PINECODE_SOURCEMAP === "1",
}

export default defineConfig({
  plugins: [
    basePath,
    stubUnusedShiki,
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
  worker: {
    format: "es",
    // Worker sub-builds (`?worker&url` for `@pierre/diffs/worker/worker.js`) do not inherit top-level
    // plugins automatically, so apply the Shiki stub plugin here too.
    plugins: () => [createStubUnusedShikiPlugin()],
  },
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
      "/redisui": {
        target: process.env.PINECODE_BACKEND ?? "http://127.0.0.1:4007",
        changeOrigin: false,
        ws: true,
      },
      "/mqttui": {
        target: process.env.PINECODE_BACKEND ?? "http://127.0.0.1:4007",
        changeOrigin: false,
        ws: true,
      },
    },
  },
  build,
})
