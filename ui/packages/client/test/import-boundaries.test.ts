import { build } from "esbuild"
import { describe, expect, test } from "vitest"
import { realpathSync } from "node:fs"
import { mkdtemp, rm, writeFile } from "node:fs/promises"
import { join, resolve, sep } from "node:path"

const directory = resolve(import.meta.dirname, "..")
const effect = realpathSync(resolve(import.meta.dirname, "../node_modules/effect"))
const schema = resolve(import.meta.dirname, "../../schema")
const protocol = resolve(import.meta.dirname, "../../protocol")

describe("public import boundaries", () => {
  test("isolates each public entrypoint", async () => {
    const root = await bundleInputs("@opencode/client", "browser")

    expect(within(root.all, effect)).toEqual([])
    expect(within(root.all, schema)).toEqual([])
    expect(within(root.all, protocol)).toEqual([])

    const promiseService = await bundleInputs("@opencode/client/service", "node")

    expect(within(promiseService.all, effect)).toEqual([])
    expect(within(promiseService.all, schema)).toEqual([])
    expect(within(promiseService.all, protocol)).toEqual([])
  })
})

async function bundleInputs(specifier: string, target: "browser" | "node") {
  const temporary = await mkdtemp(join(import.meta.dirname, ".import-boundary-"))
  const entrypoint = join(temporary, "index.ts")
  try {
    await writeFile(entrypoint, `export * from ${JSON.stringify(specifier)}`)
    const { metafile: metadata } = await build({
      absWorkingDir: directory,
      entryPoints: [entrypoint],
      platform: target,
      format: "esm",
      bundle: true,
      metafile: true,
      write: false,
    })
    if (!metadata) throw new Error("Expected bundle metadata")
    const inputs = new Map(Object.entries(metadata.inputs).map(([file, input]) => [resolve(directory, file), input]))
    const eager = new Set<string>()
    const visit = (file: string) => {
      if (eager.has(file)) return
      eager.add(file)
      inputs
        .get(file)
        ?.imports.filter((input) => !input.external && input.kind !== "dynamic-import")
        .forEach((input) => visit(resolve(directory, input.path)))
    }
    visit(entrypoint)
    return { all: Array.from(inputs.keys()), eager: Array.from(eager) }
  } finally {
    await rm(temporary, { recursive: true, force: true })
  }
}

function within(inputs: ReadonlyArray<string>, directory: string) {
  const prefix = directory.endsWith(sep) ? directory : directory + sep
  return inputs.filter((input) => input === directory || input.startsWith(prefix))
}
