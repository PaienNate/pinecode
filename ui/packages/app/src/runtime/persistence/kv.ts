import { withBasePath } from "@/runtime/platform/base-path"

/** localStorage namespaces mirrored to the per-user server KV. */
const SYNC_EXACT = new Set(["settings.v3"])
const SYNC_PREFIXES = ["opencode.global.dat:", "opencode.window.browser.dat:"]

const PENDING_KEY = "opencode.kv.pending.v1"
const OWNER_KEY = "opencode.kv.owner"
const MIGRATED_KEY = "opencode.kv.migrated.v1"

const LIST_LIMIT = 500
const BATCH_LIMIT = 200
const FLUSH_DELAY_MS = 150
const HYDRATE_TIMEOUT_MS = 1500
const RETRY_MIN_MS = 1000
const RETRY_MAX_MS = 30_000

type PendingEntry = { op: "set"; value: string } | { op: "del" }

type PendingStore = Record<string, PendingEntry>

type KVListBody = {
  data?: unknown
  cursor?: { next?: unknown }
  scope?: unknown
}

type SendStatus = "ok" | "auth" | "error"

let pending: PendingStore | undefined
let hydrated = false
let hydration: Promise<void> | undefined
let flushTimer: ReturnType<typeof setTimeout> | undefined
let retryTimer: ReturnType<typeof setTimeout> | undefined
let retryDelay = RETRY_MIN_MS
let flushing: Promise<void> | undefined

export function isSyncedKey(key: string) {
  return SYNC_EXACT.has(key) || SYNC_PREFIXES.some((prefix) => key.startsWith(prefix))
}

function storageAvailable() {
  // oxlint-disable-next-line anti-slop/no-runtime-typeof -- probing for a browser global
  return typeof localStorage === "object" && localStorage !== null
}

function rawGet(key: string) {
  if (!storageAvailable()) return null
  try {
    return localStorage.getItem(key)
  } catch {
    return null
  }
}

function rawSet(key: string, value: string) {
  if (!storageAvailable()) return
  try {
    localStorage.setItem(key, value)
  } catch { /* best effort: localStorage may reject on quota or privacy mode */ }
}

function rawRemove(key: string) {
  if (!storageAvailable()) return
  try {
    localStorage.removeItem(key)
  } catch { /* best effort */ }
}

function syncedLocalKeys() {
  if (!storageAvailable()) return []
  const keys: string[] = []
  try {
    for (let index = 0; index < localStorage.length; index++) {
      const key = localStorage.key(index)
      if (key && isSyncedKey(key)) keys.push(key)
    }
  } catch { /* best effort */ }
  return keys
}

function loadPending(): PendingStore {
  if (pending) return pending
  pending = {}
  const raw = rawGet(PENDING_KEY)
  if (!raw) return pending
  try {
    const parsed: unknown = JSON.parse(raw)
    if (!parsed || typeof parsed !== "object" || Array.isArray(parsed)) return pending
    for (const [key, value] of Object.entries(parsed as Record<string, unknown>)) {
      if (!isSyncedKey(key) || !value || typeof value !== "object") continue
      const entry = value as { op?: unknown; value?: unknown }
      if (entry.op === "del") pending[key] = { op: "del" }
      else if (entry.op === "set" && typeof entry.value === "string") pending[key] = { op: "set", value: entry.value }
    }
  } catch {
    pending = {}
  }
  return pending
}

function savePending() {
  const entries = loadPending()
  if (Object.keys(entries).length === 0) rawRemove(PENDING_KEY)
  else rawSet(PENDING_KEY, JSON.stringify(entries))
}

function statusOf(response: Response): SendStatus {
  if (response.ok) return "ok"
  if (response.status === 401 || response.status === 403) return "auth"
  return "error"
}

type KVItem = { key: string; value: string }

async function fetchAll(signal: AbortSignal): Promise<{ status: "ok"; scope: string; items: Map<string, string> } | { status: "auth" | "error" }> {
  // oxlint-disable-next-line anti-slop/no-runtime-typeof -- probing for a browser global
  if (typeof fetch !== "function") return { status: "error" }
  const items = new Map<string, string>()
  let scope = ""
  let cursor = ""
  try {
    for (let page = 0; page < 100; page++) {
      const query = new URLSearchParams({ limit: String(LIST_LIMIT) })
      if (cursor) query.set("cursor", cursor)
      const response = await fetch(`${withBasePath("/api/kv/items")}?${query.toString()}`, {
        credentials: "same-origin",
        cache: "no-store",
        signal,
      })
      const status = statusOf(response)
      if (status !== "ok") return { status }
      const body = (await response.json()) as KVListBody
      if (typeof body.scope === "string") scope = body.scope
      if (Array.isArray(body.data)) {
        for (const raw of body.data) {
          if (!raw || typeof raw !== "object") continue
          const entry = raw as { key?: unknown; value?: unknown }
          if (typeof entry.key === "string" && typeof entry.value === "string") items.set(entry.key, entry.value)
        }
      }
      const next = body.cursor && typeof body.cursor.next === "string" ? body.cursor.next : ""
      if (!next) break
      cursor = next
    }
  } catch {
    return { status: "error" }
  }
  return { status: "ok", scope, items }
}

async function putAll(items: KVItem[], options: { signal?: AbortSignal; keepalive?: boolean } = {}): Promise<SendStatus> {
  // oxlint-disable-next-line anti-slop/no-runtime-typeof -- probing for a browser global
  if (typeof fetch !== "function") return "error"
  try {
    for (let offset = 0; offset < items.length; offset += BATCH_LIMIT) {
      const chunk = items.slice(offset, offset + BATCH_LIMIT)
      const response = await fetch(withBasePath("/api/kv/items"), {
        method: "PUT",
        credentials: "same-origin",
        cache: "no-store",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ items: chunk }),
        signal: options.signal,
        keepalive: options.keepalive,
      })
      const status = statusOf(response)
      if (status !== "ok") return status
    }
  } catch {
    return "error"
  }
  return "ok"
}

async function deleteAll(keys: string[], options: { signal?: AbortSignal; keepalive?: boolean } = {}): Promise<SendStatus> {
  // oxlint-disable-next-line anti-slop/no-runtime-typeof -- probing for a browser global
  if (typeof fetch !== "function") return "error"
  try {
    for (let offset = 0; offset < keys.length; offset += BATCH_LIMIT) {
      const chunk = keys.slice(offset, offset + BATCH_LIMIT)
      const response = await fetch(withBasePath("/api/kv/items/delete"), {
        method: "POST",
        credentials: "same-origin",
        cache: "no-store",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ keys: chunk }),
        signal: options.signal,
        keepalive: options.keepalive,
      })
      const status = statusOf(response)
      if (status !== "ok") return status
    }
  } catch {
    return "error"
  }
  return "ok"
}

async function hydrateOnce(signal: AbortSignal) {
  const pulled = await fetchAll(signal)
  if (pulled.status !== "ok") return false
  const remote = pulled.items
  const localKeys = syncedLocalKeys()
  const local = new Map(localKeys.map((key) => [key, rawGet(key)] as const))
  const previousOwner = rawGet(OWNER_KEY)
  if (previousOwner && pulled.scope && previousOwner !== pulled.scope) {
    for (const key of localKeys) rawRemove(key)
    pending = {}
    savePending()
    local.clear()
  }
  if (pulled.scope) rawSet(OWNER_KEY, pulled.scope)

  const migrated = rawGet(MIGRATED_KEY) === "1"
  const queued = { ...loadPending() }
  if (!migrated) {
    const upload: KVItem[] = []
    for (const [key, value] of local) {
      if (value === null || remote.has(key) || queued[key]) continue
      upload.push({ key, value })
    }
    if (upload.length > 0 && (await putAll(upload, { signal })) !== "ok") return false
    rawSet(MIGRATED_KEY, "1")
  }

  for (const [key, value] of remote) {
    if (isSyncedKey(key)) rawSet(key, value)
  }
  if (migrated) {
    for (const key of syncedLocalKeys()) {
      if (!remote.has(key) && !queued[key]) rawRemove(key)
    }
  }
  for (const [key, entry] of Object.entries(queued)) {
    if (entry.op === "set") rawSet(key, entry.value)
    else rawRemove(key)
  }
  hydrated = true
  return true
}

/**
 * Pull the current user's UI KV snapshot into localStorage and replay pending
 * local edits. Safe to call repeatedly; failures leave local state untouched.
 */
export function hydrateRemote(options: { timeoutMs?: number } = {}): Promise<void> {
  if (hydrated) return flushRemote()
  if (hydration) return hydration
  const timeoutMs = options.timeoutMs ?? HYDRATE_TIMEOUT_MS
  const controller = new AbortController()
  const timer = setTimeout(() => controller.abort(), timeoutMs)
  hydration = hydrateOnce(controller.signal)
    .then(
      (ok) => {
        if (ok) void flushRemote()
        else if (Object.keys(loadPending()).length > 0) scheduleRetry()
      },
      () => {
        if (Object.keys(loadPending()).length > 0) scheduleRetry()
      },
    )
    .finally(() => {
      clearTimeout(timer)
      hydration = undefined
    })
  return hydration
}

function scheduleFlush(delay = FLUSH_DELAY_MS) {
  if (!hydrated) {
    if (hydration === undefined) void hydrateRemote()

    return
  }
  if (flushTimer !== undefined) return
  flushTimer = setTimeout(() => {
    flushTimer = undefined
    void flushRemote()
  }, delay)
}

function scheduleRetry() {
  if (retryTimer !== undefined) return
  const delay = retryDelay
  retryDelay = Math.min(retryDelay * 2, RETRY_MAX_MS)
  retryTimer = setTimeout(() => {
    retryTimer = undefined
    if (hydrated) void flushRemote()
    else void hydrateRemote()
  }, delay)
}

function forgetSent(sent: KVItem[]) {
  const current = loadPending()
  for (const item of sent) {
    const entry = current[item.key]
    if (entry && entry.op === "set" && entry.value === item.value) delete current[item.key]
  }
  savePending()
}

function forgetDeleted(deleted: string[]) {
  const current = loadPending()
  for (const key of deleted) {
    const entry = current[key]
    if (entry && entry.op === "del") delete current[key]
  }
  savePending()
}

async function runFlush(keepalive: boolean) {
  const entries = loadPending()
  const sets = Object.entries(entries).flatMap(([key, entry]) =>
    entry.op === "set" ? [{ key, value: entry.value }] : [],
  )
  const dels = Object.entries(entries).flatMap(([key, entry]) => (entry.op === "del" ? [key] : []))
  if (sets.length === 0 && dels.length === 0) return
  // oxlint-disable-next-line anti-slop/no-runtime-typeof -- probing for a browser global
  if (typeof fetch !== "function") return

  if (sets.length > 0) {
    const status = await putAll(sets, { keepalive })
    if (status === "ok") forgetSent(sets)
    else if (status === "error") scheduleRetry()
    else return
  }
  if (dels.length > 0) {
    const status = await deleteAll(dels, { keepalive })
    if (status === "ok") forgetDeleted(dels)
    else if (status === "error") scheduleRetry()
    else return
  }
  retryDelay = RETRY_MIN_MS
  if (Object.keys(loadPending()).length > 0) scheduleFlush()
}

/** Push queued key/value changes to the server KV. */
export function flushRemote(keepalive = false): Promise<void> {
  if (flushing) return flushing
  const task = runFlush(keepalive).finally(() => {
    flushing = undefined
  })
  flushing = task
  return task
}

/** Record a local edit for sync and schedule a push. */
export function remoteSet(key: string, value: string) {
  if (!isSyncedKey(key)) return
  loadPending()[key] = { op: "set", value }
  savePending()
  scheduleFlush()
}

/** Record a local deletion for sync and schedule a push. */
export function remoteDelete(key: string) {
  if (!isSyncedKey(key)) return
  loadPending()[key] = { op: "del" }
  savePending()
  scheduleFlush()
}

/** Forget the current hydration on sign-out / credential loss so the next login pulls its own snapshot. */
export function resetRemoteSession() {
  hydrated = false
  hydration = undefined
  if (flushTimer !== undefined) clearTimeout(flushTimer)
  flushTimer = undefined
  if (retryTimer !== undefined) clearTimeout(retryTimer)
  retryTimer = undefined
  retryDelay = RETRY_MIN_MS
}

/** Clears module state between tests. */
export function resetRemoteForTests() {
  pending = undefined
  flushing = undefined
  resetRemoteSession()
}
