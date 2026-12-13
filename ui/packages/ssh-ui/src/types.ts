export type SSHAuthType = "password" | "key"
export type SSHProxyType = "none" | "socks5" | "http" | "jump"
export type SSHAIPolicy = "readonly" | "ask-write" | "allow-all" | "deny"
export type SSHShellStatus = "running" | "exited" | "closed"

export type SSHFolder = {
  id: string
  name: string
  parentId: string
  sortOrder: number
  createdAt: number
  updatedAt: number
}

export type SSHHost = {
  id: string
  folderId: string
  name: string
  host: string
  port: number
  username: string
  authType: SSHAuthType
  hasPassword: boolean
  hasPrivateKey: boolean
  hasPassphrase: boolean
  proxyType: SSHProxyType
  proxyHost: string
  proxyPort: number
  proxyUser: string
  hasProxyPass: boolean
  jumpHostId: string
  note: string
  aiPolicy: SSHAIPolicy
  hostFingerprint: string
  lastConnectedAt: number
  createdAt: number
  updatedAt: number
  connected: boolean
}

export type SSHHostUpsert = {
  folderId?: string
  name?: string
  host: string
  port?: number
  username?: string
  authType?: SSHAuthType
  password?: string
  clearPassword?: boolean
  privateKey?: string
  clearPrivateKey?: boolean
  passphrase?: string
  clearPassphrase?: boolean
  proxyType?: SSHProxyType
  proxyHost?: string
  proxyPort?: number
  proxyUser?: string
  proxyPass?: string
  clearProxyPass?: boolean
  jumpHostId?: string
  note?: string
  aiPolicy?: SSHAIPolicy
  resetHostKey?: boolean
}

export type SSHTestResult = {
  ok: boolean
  latencyMs: number
  serverVersion?: string
  fingerprint?: string
  error?: string
}

export type SSHShell = {
  id: string
  hostId: string
  hostName: string
  title: string
  cols: number
  rows: number
  cwd: string
  status: SSHShellStatus
  exitCode: number
  createdAt: number
}

export type SSHSFTPEntry = {
  name: string
  path: string
  isDir: boolean
  isSymlink: boolean
  size: number
  modTime: number
  mode: string
  permissions: number
  owner: string
  group: string
  uid: number
  gid: number
}

export type SSHSFTPListResult = {
  path: string
  parent: string
  home: string
  data: SSHSFTPEntry[]
}

export type SSHSFTPReadResult = {
  path: string
  content: string
  truncated: boolean
}

export type SSHProcess = {
  pid: number
  user: string
  cpuPercent: number
  memPercent: number
  rssBytes: number
  command: string
}

export type SSHMetrics = {
  timestamp: number
  latencyMs: number
  hostname: string
  os: string
  uptimeSec: number
  load1: number
  load5: number
  load15: number
  cpuPercent: number
  cpuCores: number
  memTotalBytes: number
  memUsedBytes: number
  swapTotalBytes: number
  swapUsedBytes: number
  diskMount: string
  diskTotalBytes: number
  diskUsedBytes: number
  netRxBytesPerSec: number
  netTxBytesPerSec: number
  processes: SSHProcess[]
}

export type SSHUploadProgress = {
  loaded: number
  total: number
  percent: number
  bytesPerSec: number
}

export type SSHHighlightToken = {
  text: string
  color?: string
}

export type SSHHighlightResult = {
  language: string
  lines: SSHHighlightToken[][]
}

/**
 * Optional syntax highlighter hook injected by the host application (e.g.
 * PineCode's @pierre/highlights) so @opencode/ssh-ui stays standalone and
 * decoupled while supporting all languages when embedded.
 */
export type SSHHighlightFn = (code: string, filename: string) => Promise<SSHHighlightResult | undefined>

export type SSHTransport = {
  scopeKey: string

  listFolders(): Promise<SSHFolder[]>
  createFolder(input: { name: string; parentId?: string; sortOrder?: number }): Promise<SSHFolder>
  updateFolder(id: string, input: { name?: string; parentId?: string; sortOrder?: number }): Promise<SSHFolder>
  deleteFolder(id: string): Promise<void>

  listHosts(): Promise<SSHHost[]>
  createHost(input: SSHHostUpsert): Promise<SSHHost>
  updateHost(id: string, input: SSHHostUpsert): Promise<SSHHost>
  deleteHost(id: string): Promise<void>
  testHost(input: { hostId?: string; draft?: SSHHostUpsert }): Promise<SSHTestResult>
  importLocalConfig(input?: { configPath?: string; folderId?: string }): Promise<SSHHost[]>

  listShells(): Promise<SSHShell[]>
  createShell(input: { hostId: string; cols?: number; rows?: number }): Promise<SSHShell>
  deleteShell(id: string): Promise<void>

  shellWSURL(shellId: string): string

  sftpList(hostId: string, path: string): Promise<SSHSFTPListResult>
  sftpMkdir(hostId: string, path: string): Promise<void>
  sftpRename(hostId: string, oldPath: string, newPath: string): Promise<void>
  sftpDelete(hostId: string, path: string): Promise<void>
  sftpRead(hostId: string, path: string): Promise<SSHSFTPReadResult>
  sftpWrite(hostId: string, path: string, content: string): Promise<{ path: string; bytes: number }>
  sftpDownloadURL(hostId: string, path: string): string
  sftpUpload(
    hostId: string,
    targetDir: string,
    file: File,
    onProgress?: (progress: SSHUploadProgress) => void,
  ): Promise<void>

  sampleMetrics(hostId: string): Promise<SSHMetrics>
}
