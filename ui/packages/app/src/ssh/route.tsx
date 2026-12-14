import { Title } from "@solidjs/meta"
import { codeToTokens, isSupportedLanguage } from "@pierre/highlights"
import { OpenCodeTheme } from "@opencode/ui/context/highlight-theme"
import { createMemo, createSignal, For, Show } from "solid-js"
import {
  SSHWorkspace,
  type SSHHighlightFn,
  type SSHLabels,
  type SSHTransport,
} from "@opencode/ssh-ui"
import { useLanguage } from "@/runtime/i18n/language"
import { authTokenFromCredentials, createApiForServer } from "@/runtime/server/api"
import { ServerConnection, useServers } from "@/runtime/server/registry"
import { useToolboxFavicon } from "@/toolbox/icons"
import { useToolboxSettings } from "@/toolbox/use-toolbox"

function buildServerBase(serverUrl: string): string {
  const trimmed = serverUrl.trim()
  if (trimmed) return trimmed.endsWith("/") ? trimmed : `${trimmed}/`
  return typeof window !== "undefined" ? `${window.location.origin}/` : "http://127.0.0.1:4007/"
}

const FILENAME_LANG_MAP: Record<string, string> = {
  dockerfile: "dockerfile",
  makefile: "makefile",
  gnumakefile: "makefile",
  caddyfile: "nginx",
  vagrantfile: "ruby",
  gemfile: "ruby",
  jenkinsfile: "groovy",
  ".bashrc": "bash",
  ".zshrc": "bash",
  ".profile": "bash",
  ".env": "dotenv",
  ".gitignore": "gitignore",
  ".dockerignore": "gitignore",
}

const EXT_LANG_MAP: Record<string, string> = {
  ts: "typescript",
  tsx: "tsx",
  mts: "typescript",
  cts: "typescript",
  js: "javascript",
  jsx: "jsx",
  mjs: "javascript",
  cjs: "javascript",
  go: "go",
  rs: "rust",
  py: "python",
  rb: "ruby",
  java: "java",
  kt: "kotlin",
  scala: "scala",
  c: "c",
  h: "c",
  cc: "cpp",
  cpp: "cpp",
  cxx: "cpp",
  hpp: "cpp",
  cs: "csharp",
  php: "php",
  swift: "swift",
  sh: "bash",
  bash: "bash",
  zsh: "bash",
  fish: "fish",
  ps1: "powershell",
  bat: "batch",
  cmd: "batch",
  json: "json",
  jsonc: "jsonc",
  yaml: "yaml",
  yml: "yaml",
  toml: "toml",
  ini: "ini",
  cfg: "ini",
  conf: "nginx",
  service: "ini",
  socket: "ini",
  timer: "ini",
  env: "dotenv",
  xml: "xml",
  html: "html",
  htm: "html",
  css: "css",
  scss: "scss",
  less: "less",
  vue: "vue",
  svelte: "svelte",
  md: "markdown",
  mdx: "mdx",
  sql: "sql",
  graphql: "graphql",
  gql: "graphql",
  proto: "proto",
  tf: "hcl",
  hcl: "hcl",
  lua: "lua",
  r: "r",
  pl: "perl",
  diff: "diff",
  patch: "diff",
  log: "log",
  dockerfile: "dockerfile",
  nginx: "nginx",
}

function guessLanguage(filename: string): string {
  const base = (filename.split("/").pop() || filename).toLowerCase()
  if (FILENAME_LANG_MAP[base]) return FILENAME_LANG_MAP[base]
  if (base.startsWith(".env.")) return "dotenv"
  if (base.startsWith("dockerfile.")) return "dockerfile"
  const dot = base.lastIndexOf(".")
  if (dot > 0 && dot < base.length - 1) {
    const ext = base.slice(dot + 1)
    if (EXT_LANG_MAP[ext]) return EXT_LANG_MAP[ext]
    if (isSupportedLanguage(ext)) return ext
  }
  return "text"
}

const highlightSSHFile: SSHHighlightFn = (code, filename) => {
  const guessed = guessLanguage(filename)
  const lang = isSupportedLanguage(guessed) ? guessed : "text"
  if (lang === "text") {
    return Promise.resolve({
      language: "text",
      lines: code.split("\n").map((line) => (line ? [{ text: line }] : [])),
    })
  }
  const result = codeToTokens(code, { lang, theme: OpenCodeTheme })
  return Promise.resolve({
    language: lang,
    lines: result.tokens.map((line) =>
      line.map((tok) => ({
        text: tok.content,
        color: tok.color,
      })),
    ),
  })
}

function createSSHTransport(server: ServerConnection.HttpBase): SSHTransport {
  const api = createApiForServer({ server }).ssh
  const base = buildServerBase(server.url)
  const authHeader = server.password
    ? `Basic ${authTokenFromCredentials({ password: server.password })}`
    : undefined

  return {
    scopeKey: server.url || "local",

    async listFolders() {
      const res = await api.folder.list()
      return res.data
    },
    async createFolder(input) {
      return api.folder.create(input)
    },
    async updateFolder(id, input) {
      return api.folder.update({ id, ...input })
    },
    async deleteFolder(id) {
      await api.folder.delete({ id })
    },

    async listHosts() {
      const res = await api.host.list()
      return res.data
    },
    async createHost(input) {
      return api.host.create(input)
    },
    async updateHost(id, input) {
      return api.host.update({ id, ...input })
    },
    async deleteHost(id) {
      await api.host.delete({ id })
    },
    async testHost(input) {
      return api.host.test(input)
    },
    async importLocalConfig(input) {
      const res = await api.host.import.config(input ?? {})
      return res.data
    },

    async listShells() {
      const res = await api.shell.list()
      return res.data
    },
    async createShell(input) {
      return api.shell.create(input)
    },
    async deleteShell(id) {
      await api.shell.delete({ id })
    },

    shellWSURL(shellId) {
      const resolved = new URL(`api/ssh/shell/ws/${encodeURIComponent(shellId)}`, base)
      resolved.protocol = resolved.protocol === "https:" ? "wss:" : "ws:"
      return resolved.toString()
    },

    async sftpList(hostId, path) {
      const res = await api.sftp.list({ id: hostId, path })
      return {
        path: res.path,
        parent: res.parent,
        home: res.home,
        data: res.data,
      }
    },
    async sftpMkdir(hostId, path) {
      await api.sftp.mkdir({ id: hostId, path })
    },
    async sftpRename(hostId, oldPath, newPath) {
      await api.sftp.rename({ id: hostId, oldPath, newPath })
    },
    async sftpDelete(hostId, path) {
      await api.sftp.delete({ id: hostId, path })
    },
    async sftpRead(hostId, path) {
      return api.sftp.read({ id: hostId, path })
    },
    async sftpWrite(hostId, path, content) {
      return api.sftp.write({ id: hostId, path, content })
    },

    sftpDownloadURL(hostId, path) {
      const resolved = new URL(`api/ssh/hosts/${encodeURIComponent(hostId)}/sftp/download`, base)
      resolved.searchParams.set("path", path)
      return resolved.toString()
    },

    sftpUpload(hostId, targetDir, file, onProgress) {
      return new Promise<void>((resolve, reject) => {
        const resolved = new URL(`api/ssh/hosts/${encodeURIComponent(hostId)}/sftp/upload`, base)
        const dirWithSlash = targetDir.endsWith("/") ? targetDir : `${targetDir}/`
        resolved.searchParams.set("path", dirWithSlash)

        const form = new FormData()
        form.append("file", file, file.name)

        const xhr = new XMLHttpRequest()
        xhr.open("POST", resolved.toString())
        xhr.withCredentials = true
        if (authHeader) {
          xhr.setRequestHeader("Authorization", authHeader)
        }

        const startTime = performance.now()
        let lastTime = startTime
        let lastLoaded = 0
        let smoothedSpeed = 0

        xhr.upload.onprogress = (ev) => {
          const total = ev.lengthComputable && ev.total > 0 ? ev.total : Math.max(1, file.size)
          const loaded = Math.min(total, ev.loaded)
          const now = performance.now()
          const dtSec = (now - lastTime) / 1000
          if (dtSec >= 0.12) {
            const instant = (loaded - lastLoaded) / dtSec
            smoothedSpeed = smoothedSpeed > 0 ? smoothedSpeed * 0.6 + instant * 0.4 : instant
            lastTime = now
            lastLoaded = loaded
          } else if (smoothedSpeed === 0 && now > startTime) {
            smoothedSpeed = loaded / ((now - startTime) / 1000)
          }
          onProgress?.({
            loaded,
            total,
            percent: Math.min(100, Math.round((loaded / total) * 100)),
            bytesPerSec: Math.max(0, Math.round(smoothedSpeed)),
          })
        }

        xhr.onload = () => {
          if (xhr.status >= 200 && xhr.status < 300) {
            const elapsedSec = Math.max(0.05, (performance.now() - startTime) / 1000)
            onProgress?.({
              loaded: file.size,
              total: file.size,
              percent: 100,
              bytesPerSec: Math.round(file.size / elapsedSec),
            })
            resolve()
            return
          }
          try {
            const parsed = JSON.parse(xhr.responseText) as { message?: string }
            reject(new Error(parsed.message || `Upload failed (${xhr.status})`))
          } catch {
            reject(new Error(xhr.responseText || `Upload failed (${xhr.status})`))
          }
        }
        xhr.onerror = () => reject(new Error("Network error during SFTP upload"))
        xhr.send(form)
      })
    },

    async sampleMetrics(hostId) {
      return api.host.metrics({ id: hostId })
    },
  }
}

export default function SSHRoute() {
  useToolboxFavicon("ssh")
  const language = useLanguage()
  const t = language.t
  const servers = useServers()
  const toolbox = useToolboxSettings()
  const [serverKey, setServerKey] = createSignal("")

  const selected = createMemo(
    () => servers.list.find((conn) => ServerConnection.key(conn) === serverKey()) ?? servers.list[0],
  )

  const labels = createMemo<SSHLabels>(() => ({
    title: t("ssh.title"),
    sessions: t("ssh.sessions"),
    sftp: t("ssh.sftp"),
    searchHosts: t("ssh.searchHosts"),
    newHost: t("ssh.newHost"),
    newFolder: t("ssh.newFolder"),
    newSubfolder: t("ssh.newSubfolder"),
    importSSHConfig: t("ssh.importSSHConfig"),
    importing: t("ssh.importing"),
    importedCount: (count) => t("ssh.importedCount", { count }),
    refresh: t("ssh.refresh"),
    noHosts: t("ssh.noHosts"),
    noHostsHint: t("ssh.noHostsHint"),
    folderNamePrompt: t("ssh.folderNamePrompt"),
    renameFolderTitle: t("ssh.renameFolderTitle"),
    renamePrompt: t("ssh.renamePrompt"),
    deleteFolderTitle: t("ssh.deleteFolderTitle"),
    deleteHostTitle: t("ssh.deleteHostTitle"),
    confirmDeleteFolder: (name) => t("ssh.confirmDeleteFolder", { name }),
    confirmDeleteHost: (name) => t("ssh.confirmDeleteHost", { name }),
    connect: t("ssh.connect"),
    openNewTab: t("ssh.openNewTab"),
    browseSFTP: t("ssh.browseSFTP"),
    copyAddress: t("ssh.copyAddress"),
    duplicate: t("ssh.duplicate"),
    edit: t("ssh.edit"),
    delete: t("ssh.delete"),
    moreActions: t("ssh.moreActions"),
    rootFolder: t("ssh.rootFolder"),
    doubleClickHint: t("ssh.doubleClickHint"),
    copiedToast: (value) => t("ssh.copiedToast", { value }),
    savedToast: (target) => t("ssh.savedToast", { target }),
    addHostTitle: t("ssh.addHostTitle"),
    editHostTitle: t("ssh.editHostTitle"),
    duplicateHostTitle: t("ssh.duplicateHostTitle"),
    displayName: t("ssh.displayName"),
    folder: t("ssh.folder"),
    hostname: t("ssh.hostname"),
    port: t("ssh.port"),
    username: t("ssh.username"),
    authSection: t("ssh.authSection"),
    authPassword: t("ssh.authPassword"),
    authPrivateKey: t("ssh.authPrivateKey"),
    password: t("ssh.password"),
    passwordSavedPlaceholder: t("ssh.passwordSavedPlaceholder"),
    clearSaved: t("ssh.clearSaved"),
    privateKey: t("ssh.privateKey"),
    privateKeySavedPlaceholder: t("ssh.privateKeySavedPlaceholder"),
    loadKeyFile: t("ssh.loadKeyFile"),
    passphrase: t("ssh.passphrase"),
    passphraseSavedPlaceholder: t("ssh.passphraseSavedPlaceholder"),
    proxySection: t("ssh.proxySection"),
    proxyNone: t("ssh.proxyNone"),
    proxySocks5: t("ssh.proxySocks5"),
    proxyHttp: t("ssh.proxyHttp"),
    proxyJump: t("ssh.proxyJump"),
    proxyHost: t("ssh.proxyHost"),
    proxyPort: t("ssh.proxyPort"),
    proxyUser: t("ssh.proxyUser"),
    proxyPass: t("ssh.proxyPass"),
    jumpHost: t("ssh.jumpHost"),
    selectJumpHost: t("ssh.selectJumpHost"),
    aiPolicy: t("ssh.aiPolicy"),
    aiPolicyAskWrite: t("ssh.aiPolicyAskWrite"),
    aiPolicyReadOnly: t("ssh.aiPolicyReadOnly"),
    aiPolicyAllowAll: t("ssh.aiPolicyAllowAll"),
    aiPolicyDeny: t("ssh.aiPolicyDeny"),
    note: t("ssh.note"),
    notePlaceholder: t("ssh.notePlaceholder"),
    hostFingerprint: t("ssh.hostFingerprint"),
    resetHostKey: t("ssh.resetHostKey"),
    testConnection: t("ssh.testConnection"),
    testing: t("ssh.testing"),
    testSuccess: (ms) => t("ssh.testSuccess", { ms }),
    cancel: t("ssh.cancel"),
    ok: t("ssh.ok"),
    save: t("ssh.save"),
    saveAndConnect: t("ssh.saveAndConnect"),
    saving: t("ssh.saving"),
    noOpenTabs: t("ssh.noOpenTabs"),
    noOpenTabsHint: t("ssh.noOpenTabsHint"),
    quickConnect: t("ssh.quickConnect"),
    newTabForHost: t("ssh.newTabForHost"),
    reconnect: t("ssh.reconnect"),
    searchTerminal: t("ssh.searchTerminal"),
    searchPlaceholder: t("ssh.searchPlaceholder"),
    disconnected: t("ssh.disconnected"),
    connecting: t("ssh.connecting"),
    exited: (code) => t("ssh.exited", { code }),
    sftpSelectHost: t("ssh.sftpSelectHost"),
    sftpPathPlaceholder: t("ssh.sftpPathPlaceholder"),
    sftpPathHistory: t("ssh.sftpPathHistory"),
    sftpNoPathHistory: t("ssh.sftpNoPathHistory"),
    sftpUp: t("ssh.sftpUp"),
    sftpHome: t("ssh.sftpHome"),
    sftpShowHidden: t("ssh.sftpShowHidden"),
    sftpNewFolder: t("ssh.sftpNewFolder"),
    sftpUpload: t("ssh.sftpUpload"),
    sftpDropHint: t("ssh.sftpDropHint"),
    sftpUploading: (pct) => t("ssh.sftpUploading", { pct }),
    sftpUploadHistory: t("ssh.sftpUploadHistory"),
    sftpClearHistory: t("ssh.sftpClearHistory"),
    sftpUploadDone: (name) => t("ssh.sftpUploadDone", { name }),
    sftpUploadFailed: (name, err) => t("ssh.sftpUploadFailed", { name, err }),
    sftpFollowCwd: t("ssh.sftpFollowCwd"),
    sftpColName: t("ssh.sftpColName"),
    sftpColSize: t("ssh.sftpColSize"),
    sftpColModified: t("ssh.sftpColModified"),
    sftpColPermissions: t("ssh.sftpColPermissions"),
    sftpColOwner: t("ssh.sftpColOwner"),
    sftpColGroup: t("ssh.sftpColGroup"),
    sftpEmptyDir: t("ssh.sftpEmptyDir"),
    sftpDownload: t("ssh.sftpDownload"),
    sftpCopyPath: t("ssh.sftpCopyPath"),
    sftpRename: t("ssh.sftpRename"),
    sftpEditFile: t("ssh.sftpEditFile"),
    sftpDeleteTitle: t("ssh.sftpDeleteTitle"),
    sftpConfirmDelete: (name) => t("ssh.sftpConfirmDelete", { name }),
    sftpNewFolderPrompt: t("ssh.sftpNewFolderPrompt"),
    sftpTruncatedNotice: t("ssh.sftpTruncatedNotice"),
    filePreviewMode: t("ssh.filePreviewMode"),
    fileEditMode: t("ssh.fileEditMode"),
    fileLines: t("ssh.fileLines"),
    fileUnsaved: t("ssh.fileUnsaved"),
    fileHighlighting: t("ssh.fileHighlighting"),
    fileLargePerfNotice: t("ssh.fileLargePerfNotice"),
    fileLongLineNotice: (maxChars) => t("ssh.fileLongLineNotice", { maxChars: maxChars.toLocaleString() }),
    fileForceHighlight: t("ssh.fileForceHighlight"),
    fileWordWrap: t("ssh.fileWordWrap"),
    fileFind: t("ssh.fileFind"),
    copyContent: t("ssh.copyContent"),
    monitorTitle: t("ssh.monitorTitle"),
    monitorLatency: t("ssh.monitorLatency"),
    monitorCPU: t("ssh.monitorCPU"),
    monitorMemory: t("ssh.monitorMemory"),
    monitorSwap: t("ssh.monitorSwap"),
    monitorDisk: t("ssh.monitorDisk"),
    monitorNetwork: t("ssh.monitorNetwork"),
    monitorLoad: t("ssh.monitorLoad"),
    monitorUptime: t("ssh.monitorUptime"),
    monitorEnable: t("ssh.monitorEnable"),
    monitorCollapse: t("ssh.monitorCollapse"),
    monitorExpand: t("ssh.monitorExpand"),
    monitorWaiting: t("ssh.monitorWaiting"),
    monitorProcesses: t("ssh.monitorProcesses"),
    monitorSortCPU: t("ssh.monitorSortCPU"),
    monitorSortMem: t("ssh.monitorSortMem"),
    monitorColPID: t("ssh.monitorColPID"),
    monitorColUser: t("ssh.monitorColUser"),
    monitorColCPU: t("ssh.monitorColCPU"),
    monitorColMem: t("ssh.monitorColMem"),
    monitorColRSS: t("ssh.monitorColRSS"),
    monitorColCommand: t("ssh.monitorColCommand"),
    monitorNoProcesses: t("ssh.monitorNoProcesses"),
  }))

  return (
    <section class="flex h-full min-h-0 w-full min-w-0 flex-1 flex-col overflow-hidden bg-v2-background-bg-base">
      <Title>{`${t("ssh.title")} · PineCode`}</Title>
      <Show
        when={toolbox.settings().ssh}
        fallback={
          <div class="flex flex-1 flex-col items-center justify-center gap-3 p-8 text-center">
            <div class="text-base font-medium text-v2-text-text-base">{t("ssh.disabledTitle")}</div>
            <p class="max-w-md text-xs leading-relaxed text-v2-text-text-muted">{t("ssh.disabledDesc")}</p>
            <button
              type="button"
              disabled={toolbox.isSaving()}
              onClick={() => void toolbox.update({ ssh: true })}
              class="rounded-md border border-v2-state-border-info bg-v2-state-bg-info px-3.5 py-1.5 text-xs font-medium text-v2-state-fg-info transition-opacity hover:opacity-90 disabled:opacity-50"
            >
              {t("ssh.enableButton")}
            </button>
          </div>
        }
      >
        <Show when={servers.list.length > 1}>
          <header class="flex items-center justify-between gap-2 border-b border-border-weak-base px-3 py-1.5">
            <span class="text-xs font-medium text-v2-text-text-base">{t("ssh.title")}</span>
            <select
              aria-label={t("personalFiles.server")}
              class="max-w-full min-w-0 rounded border border-border-weak-base bg-v2-background-bg-base px-2 py-0.5 text-xs text-v2-text-text-base"
              value={selected() && ServerConnection.key(selected())}
              onChange={(event) => setServerKey(event.currentTarget.value)}
            >
              <For each={servers.list}>
                {(conn) => <option value={ServerConnection.key(conn)}>{servers.label(conn) || ServerConnection.key(conn)}</option>}
              </For>
            </select>
          </header>
        </Show>
        <Show when={selected()} keyed>
          {(conn) => (
            <Show when={ServerConnection.http(conn)} keyed>
              {(server) => (
                <SSHWorkspace
                  transport={createSSHTransport(server)}
                  labels={labels()}
                  highlightCode={highlightSSHFile}
                />
              )}
            </Show>
          )}
        </Show>
      </Show>
    </section>
  )
}
