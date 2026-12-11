const POSIX_ROOT_SEGMENTS = new Set([
  "home",
  "Users",
  "tmp",
  "var",
  "opt",
  "etc",
  "usr",
  "mnt",
  "Volumes",
  "media",
  "srv",
  "root",
  "private",
  "nix",
  "run",
  "bin",
  "sbin",
  "lib",
  "lib64",
  "proc",
  "sys",
  "dev",
  "boot",
])

function isWindowsPath(value: string): boolean {
  return /^[A-Za-z]:(?:[/\\]|$)/.test(value) || value.startsWith("\\\\")
}

function firstPosixSegment(value: string): string | undefined {
  if (!value.startsWith("/") || value.startsWith("//")) return undefined
  const segment = value.slice(1).split("/", 1)[0]
  return segment || undefined
}

/**
 * Filters out paths that cannot exist on the server's filesystem before probing `/api/fs/list`.
 * Avoids sending Windows drive paths (`C:/...`) to POSIX servers and virtual URL routes
 * (`/api/...`, `/v2/...`, `/v3/...`, `/debug/...`) that appear in inline code.
 */
export function canProbePath(file: string, root: string, home = ""): boolean {
  if (!file) return false

  if (file.startsWith("\\\\") || file.startsWith("//")) return false

  const windowsServer = isWindowsPath(root) || isWindowsPath(home)
  const windowsTarget = /^[A-Za-z]:[/\\]/.test(file)
  const posixTarget = file.startsWith("/")

  if (windowsServer) {
    if (posixTarget) return false
    return true
  }

  if (windowsTarget) return false

  if (!posixTarget) return true

  const segment = firstPosixSegment(file)
  if (!segment) return false

  if (POSIX_ROOT_SEGMENTS.has(segment)) return true
  if (segment === firstPosixSegment(root)) return true
  if (segment === firstPosixSegment(home)) return true

  return false
}

type CacheEntry = {
  readonly files: ReadonlySet<string> | null
  readonly expiresAt: number
}

const DEFAULT_TTL_MS = 30_000
const DEFAULT_MAX_ENTRIES = 256

/**
 * Caches parent-directory file listings (including negative/error results) and deduplicates
 * concurrent probes for the same directory so markdown link checks do not spam `/api/fs/list`.
 */
export function createDirectoryExistsCache(options: {
  readonly list: (dir: string | undefined) => Promise<ReadonlySet<string>>
  readonly ttlMs?: number
  readonly maxEntries?: number
  readonly now?: () => number
}) {
  const ttlMs = options.ttlMs ?? DEFAULT_TTL_MS
  const maxEntries = options.maxEntries ?? DEFAULT_MAX_ENTRIES
  const now = options.now ?? Date.now

  const entries = new Map<string, CacheEntry>()
  const inflight = new Map<string, Promise<ReadonlySet<string> | null>>()
  let epoch = 0

  const store = (key: string, files: ReadonlySet<string> | null, at: number) => {
    entries.delete(key)
    entries.set(key, { files, expiresAt: at + ttlMs })
    while (entries.size > maxEntries) {
      const oldest = entries.keys().next().value
      if (oldest === undefined) break
      entries.delete(oldest)
    }
  }

  const hasFile = (dir: string | undefined, filename: string): Promise<boolean> => {
    const key = dir ?? ""
    const currentTime = now()
    const cached = entries.get(key)
    if (cached && currentTime < cached.expiresAt) {
      return Promise.resolve(cached.files !== null && cached.files.has(filename))
    }

    const existing = inflight.get(key)
    if (existing) {
      return existing.then((files) => files !== null && files.has(filename))
    }

    const generation = epoch
    const request = options
      .list(dir)
      .then(
        (files): ReadonlySet<string> | null => files,
        (): ReadonlySet<string> | null => null,
      )
      .then((files) => {
        if (inflight.get(key) === request) inflight.delete(key)
        if (generation === epoch) store(key, files, now())
        return files
      })

    inflight.set(key, request)
    return request.then((files) => files !== null && files.has(filename))
  }

  const invalidate = (dir?: string) => {
    if (dir === undefined) {
      epoch += 1
      entries.clear()
      inflight.clear()
      return
    }
    const trimmed = dir.replace(/\/+$/, "")
    entries.delete(dir)
    entries.delete(trimmed)
    entries.delete(trimmed ? `${trimmed}/` : "")
  }

  return { hasFile, invalidate }
}
