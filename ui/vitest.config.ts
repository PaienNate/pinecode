import { createRequire } from "node:module"
import { join } from "node:path"
import { fileURLToPath } from "node:url"
import Icons from "unplugin-icons/vite"
import solid from "vite-plugin-solid"
import { defineConfig } from "vitest/config"

// Vite otherwise adds the development export condition to test workers.
process.env.NODE_ENV = "production"

const path = (value: string) => fileURLToPath(new URL(value, import.meta.url))
const appRequire = createRequire(new URL("./packages/app/package.json", import.meta.url))
const solidClient = join(appRequire.resolve("solid-js/package.json"), "../dist/solid.js")
const suites = ["app/src", "gui-plugins/src", "client/test", "patchmark/test", "plugin/test", "protocol/test", "schema/test", "session-ui/src", "ui/src", "util"]

export default defineConfig({
  test: {
    maxWorkers: 6,
    update: "none",
    projects: suites.map((suite) => {
      const name = suite.split("/")[0]
      const dom = ["app", "gui-plugins", "session-ui"].includes(name)
      const browser = dom || ["client", "plugin", "session-ui", "ui"].includes(name)
      return {
        root: path(`./packages/${name}`),
        plugins: browser ? [Icons({ compiler: "solid", autoInstall: false }), solid({ hot: false, dev: false })] : [],
        resolve: {
          conditions: browser ? ["browser", "module"] : ["node", "module"],
          alias: [
            { find: /^solid-js$/, replacement: solidClient },
            ...(name === "app" ? [{ find: "@", replacement: path("./packages/app/src") }] : []),
          ],
        },
        ssr: browser ? { resolve: { conditions: ["browser", "module", "node"], externalConditions: ["browser", "node"] } } : undefined,
        test: {
          name,
          environment: "node" as const,
          execArgv: browser ? ["--conditions=browser"] : [],
          server: { deps: { inline: ["solid-sonner"] } },
          include: [suite.includes("/") ? `${suite.split("/")[1]}/**/*.test.{ts,tsx}` : "{src,test}/**/*.test.{ts,tsx}"],
          setupFiles: dom ? [path("./test/happydom.ts")] : [],
          pool: "forks" as const,
          testTimeout: 5_000,
        },
      }
    }),
  },
})
