import { Title } from "@solidjs/meta"
import { createMemo, createSignal, For, Show } from "solid-js"
import { SSHWorkspace, type SSHLabels, type SSHTransport } from "@opencode/ssh-ui"
import { useLanguage } from "@/runtime/i18n/language"
import { authTokenFromCredentials, createApiForServer } from "@/runtime/server/api"
import { ServerConnection, useServers } from "@/runtime/server/registry"

function buildServerBase(serverUrl: string): string {
  const trimmed = serverUrl.trim()
  if (trimmed) return trimmed.endsWith("/") ? trimmed : `${trimmed}/`
  return typeof window !== "undefined" ? `${window.location.origin}/` : "http://127.0.0.1:4007/"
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

    sftpUpload(hostId, targetDir, files, onProgress) {
      return new Promise<void>((resolve, reject) => {
        const resolved = new URL(`api/ssh/hosts/${encodeURIComponent(hostId)}/sftp/upload`, base)
        const dirWithSlash = targetDir.endsWith("/") ? targetDir : `${targetDir}/`
        resolved.searchParams.set("path", dirWithSlash)

        const form = new FormData()
        for (const file of files) {
          form.append("file", file, file.name)
        }

        const xhr = new XMLHttpRequest()
        xhr.open("POST", resolved.toString())
        xhr.withCredentials = true
        if (authHeader) {
          xhr.setRequestHeader("Authorization", authHeader)
        }
        xhr.upload.onprogress = (ev) => {
          if (ev.lengthComputable && ev.total > 0) {
            onProgress?.(Math.min(100, Math.round((ev.loaded / ev.total) * 100)))
          }
        }
        xhr.onload = () => {
          if (xhr.status >= 200 && xhr.status < 300) {
            onProgress?.(100)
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
  const language = useLanguage()
  const t = language.t
  const servers = useServers()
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
    duplicate: t("ssh.duplicate"),
    edit: t("ssh.edit"),
    delete: t("ssh.delete"),
    moreActions: t("ssh.moreActions"),
    rootFolder: t("ssh.rootFolder"),
    doubleClickHint: t("ssh.doubleClickHint"),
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
    sftpUp: t("ssh.sftpUp"),
    sftpHome: t("ssh.sftpHome"),
    sftpShowHidden: t("ssh.sftpShowHidden"),
    sftpNewFolder: t("ssh.sftpNewFolder"),
    sftpUpload: t("ssh.sftpUpload"),
    sftpDropHint: t("ssh.sftpDropHint"),
    sftpUploading: (pct) => t("ssh.sftpUploading", { pct }),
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
    monitorTitle: t("ssh.monitorTitle"),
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
  }))

  return (
    <section class="mx-[var(--shell-inline-inset,8px)] mb-[var(--shell-bottom-inset,8px)] mt-[var(--shell-top-inset,8px)] flex min-h-0 w-[calc(100%-2*var(--shell-inline-inset,8px))] min-w-0 flex-1 flex-col overflow-hidden rounded-[10px] bg-v2-background-bg-base shadow-[var(--v2-elevation-raised)]">
      <Title>{`${t("ssh.title")} · PineCode`}</Title>
      <Show when={servers.list.length > 1}>
        <header class="flex items-center justify-between gap-2 border-b border-border-weak-base px-3 py-1.5">
          <span class="text-xs font-medium text-v2-text-text-strong">{t("ssh.title")}</span>
          <select
            aria-label={t("personalFiles.server")}
            class="max-w-full min-w-0 rounded border border-border-weak-base bg-v2-background-bg-base px-2 py-0.5 text-xs text-v2-text-text-strong"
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
            {(server) => <SSHWorkspace transport={createSSHTransport(server)} labels={labels()} />}
          </Show>
        )}
      </Show>
    </section>
  )
}
