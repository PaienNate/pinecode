import { createEffect, createSignal, For, Show } from "solid-js"
import { useQuery } from "@tanstack/solid-query"
import { Title } from "@solidjs/meta"
import { Button } from "@opencode/ui/button"
import { FileUpload } from "@opencode/ui/file-upload"
import { useLanguage } from "@/runtime/i18n/language"
import { createApiForServer } from "@/runtime/server/api"
import { progressFetch } from "@/runtime/server/upload-progress"
import { ServerConnection, useServers } from "@/runtime/server/registry"

const join = (folder: string, name: string) => {
  if (!folder) return name
  if (folder.endsWith("/")) return `${folder}${name}`
  return `${folder}/${name}`
}
const basename = (path: string) => {
  const trimmed = path.length > 1 ? path.replace(/\/+$/, "") : path
  return trimmed.split("/").at(-1) || trimmed
}
const isAbsolute = (path: string) => path.startsWith("/") || /^[A-Za-z]:\//.test(path)
const message = (error: unknown) => error instanceof Error ? error.message : String(error)

export default function PersonalFilesRoute() {
  const language = useLanguage()
  const servers = useServers()
  const [serverKey, setServerKey] = createSignal("")
  const selected = () => servers.list.find((conn) => ServerConnection.key(conn) === serverKey()) ?? servers.list[0]
  return (
    <section class="mx-[var(--shell-inline-inset,8px)] mb-[var(--shell-bottom-inset,8px)] mt-[var(--shell-top-inset,8px)] flex min-h-0 w-[calc(100%-2*var(--shell-inline-inset,8px))] min-w-0 flex-1 flex-col overflow-hidden rounded-[10px] bg-v2-background-bg-base shadow-[var(--v2-elevation-raised)]">
      <Title>{language.t("personalFiles.title")}</Title>
      <header class="flex flex-wrap items-center justify-between gap-2.5 border-b border-border-weak-base px-3 py-2.5 sm:gap-3 sm:px-4 sm:py-3">
        <h1 class="min-w-0 truncate text-base font-medium sm:text-lg">{language.t("personalFiles.title")}</h1>
        <select
          aria-label={language.t("personalFiles.server")}
          class="max-w-full min-w-0 rounded border border-border-weak-base bg-v2-background-bg-base px-2 py-1 text-xs text-v2-text-text-strong"
          value={selected() && ServerConnection.key(selected())}
          onChange={(event) => setServerKey(event.currentTarget.value)}
        >
          <For each={servers.list}>{(conn) => <option value={ServerConnection.key(conn)}>{servers.label(conn) || ServerConnection.key(conn)}</option>}</For>
        </select>
      </header>
      <Show when={selected()} keyed>{(conn) => (
        <Show when={ServerConnection.http(conn)} keyed>{(server) => <PersonalDirectory server={server} />}</Show>
      )}</Show>
    </section>
  )
}

function PersonalDirectory(props: { server: ServerConnection.HttpBase }) {
  const language = useLanguage()
  const t = language.t
  const api = createApiForServer({ server: props.server }).personal.files
  const [folder, setFolder] = createSignal("")
  const [pathInput, setPathInput] = createSignal("")
  const [name, setName] = createSignal("")
  const [error, setError] = createSignal("")
  const [busy, setBusy] = createSignal(false)
  const listing = useQuery(() => ({
    ...api.list.queryOptions({ path: folder() }),
    retry: false,
    refetchOnMount: "always" as const,
  }))
  const [cachedRoots, setCachedRoots] = createSignal<{ label: string; path: string }[]>([])
  const [cachedHome, setCachedHome] = createSignal("")
  const current = () => (listing.isPending ? undefined : listing.data)
  createEffect(() => {
    const res = current()
    if (!res) return
    if (res.roots) setCachedRoots(res.roots)
    if (res.home) setCachedHome(res.home)
  })
  const activePath = () => current()?.path ?? folder()
  const roots = () => current()?.roots ?? cachedRoots()
  const home = () => current()?.home ?? cachedHome()
  const canGoUp = () => {
    const item = current()
    if (!item || item.path === undefined) return false
    if (item.parent) return true
    return !isAbsolute(item.path) && item.path.length > 0
  }

  createEffect(() => {
    const resolved = current()?.path
    if (resolved !== undefined) setPathInput(resolved)
  })

  const refresh = (path: string) => {
    if (path === activePath() || path === folder()) void listing.refetch()
  }
  const navigate = (path: string) => {
    setError("")
    setFolder(path)
    setPathInput(path)
  }
  const act = async (fn: () => Promise<void>) => {
    if (busy()) return
    setBusy(true)
    setError("")
    try { await fn() } catch (error) { setError(message(error)) } finally { setBusy(false) }
  }
  const download = (path: string) => void act(async () => {
    const bytes = await api.download({ path })
    const url = URL.createObjectURL(new Blob([bytes], { type: "application/octet-stream" }))
    const anchor = document.createElement("a")
    anchor.href = url
    anchor.download = basename(path)
    anchor.click()
    window.setTimeout(() => URL.revokeObjectURL(url), 1000)
  })
  return (
    <>
      <div class="flex flex-col gap-2.5 border-b border-border-weak-base px-3 py-2.5 sm:gap-3 sm:px-4 sm:py-3">
        <Show when={roots().length > 0}>
          <div class="flex flex-wrap items-center gap-1.5">
            <For each={roots()}>{(root) => (
              <Button
                size="small"
                variant={activePath() === root.path ? "contrast" : "outline"}
                onClick={() => navigate(root.path)}
              >
                {home() && root.path === home() ? t("personalFiles.home") : root.label}
              </Button>
            )}</For>
          </div>
        </Show>
        <form
          class="flex flex-wrap items-center gap-2"
          onSubmit={(event) => {
            event.preventDefault()
            const target = pathInput().trim()
            if (target === folder() || target === activePath()) {
              void listing.refetch()
              return
            }
            navigate(target)
          }}
        >
          <input
            class="h-8 min-w-0 flex-1 rounded border border-border-weak-base bg-transparent px-2.5 font-mono text-xs sm:text-sm"
            aria-label={t("personalFiles.path")}
            placeholder={home() || "/"}
            value={pathInput()}
            onInput={(event) => setPathInput(event.currentTarget.value)}
          />
          <Button type="submit" size="small" class="shrink-0">{t("personalFiles.go")}</Button>
        </form>
        <div class="flex flex-wrap items-center gap-2">
          <Button size="small" disabled={!canGoUp()} onClick={() => navigate(current()?.parent ?? "")}>{t("personalFiles.up")}</Button>
          <Button size="small" onClick={() => refresh(activePath())}>{t("personalFiles.refresh")}</Button>
          <FileUpload folder={activePath()} disabled={!current()?.data} refresh={refresh}
            labels={{ upload: t("personalFiles.upload"), cancel: t("personalFiles.cancel"), done: t("personalFiles.done"), cancelled: t("personalFiles.cancelled"), target: t("personalFiles.target") }}
            upload={async (dir, file, progress, signal) => {
              await createApiForServer({ server: props.server, fetch: progressFetch(progress) }).personal.files.upload({ path: join(dir, file.name), payload: file }, { signal })
            }} />
        </div>
        <form class="flex flex-wrap items-center gap-2" onSubmit={(event) => {
          event.preventDefault()
          const value = name().trim()
          if (!value || value === "." || value === ".." || /[\\/]/.test(value)) return setError(t("personalFiles.invalidName"))
          const path = activePath()
          void act(async () => { await api.mkdir({ path: join(path, value) }); setName(""); refresh(path) })
        }}>
          <input class="h-8 min-w-0 flex-1 rounded border border-border-weak-base bg-transparent px-2.5 text-base sm:max-w-xs sm:text-sm" aria-label={t("personalFiles.folderName")} placeholder={t("personalFiles.folderName")} value={name()} onInput={(event) => setName(event.currentTarget.value)} />
          <Button type="submit" size="small" class="shrink-0" disabled={busy() || !name().trim() || !current()?.data}>{t("personalFiles.mkdir")}</Button>
        </form>
      </div>
      <div class="min-h-0 flex-1 overflow-y-auto px-3 py-2.5 sm:px-4 sm:py-3" data-scrollable>
        <Show when={listing.error ? message(listing.error) : error()}>{(detail) => <p role="alert" class="break-words text-sm text-text-critical-base">{t("personalFiles.failed")} {detail()}</p>}</Show>
        <Show when={!current() && listing.isFetching}><p role="status" class="text-sm text-v2-text-text-muted">{t("personalFiles.loading")}</p></Show>
        <Show when={current()?.data?.length === 0}><p class="text-sm text-v2-text-text-muted">{t("personalFiles.empty")}</p></Show>
        <ul>
          <For each={current()?.data}>{(entry) => (
            <li class="flex min-w-0 items-center justify-between gap-2 border-b border-border-weak-base py-2">
              <Show when={entry.type === "directory"} fallback={<><span class="min-w-0 flex-1 truncate text-sm">{basename(entry.path)}</span><Button size="small" class="shrink-0" disabled={busy()} onClick={() => download(entry.path)}>{t("personalFiles.download")}</Button></>}>
                <Button size="small" class="min-w-0 max-w-full" onClick={() => navigate(entry.path)}><span class="truncate">{basename(entry.path)} /</span></Button>
              </Show>
            </li>
          )}</For>
        </ul>
      </div>
    </>
  )
}
