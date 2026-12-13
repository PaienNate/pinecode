export type SSHLabels = {
  title: string
  sessions: string
  sftp: string
  searchHosts: string
  newHost: string
  newFolder: string
  newSubfolder: string
  importSSHConfig: string
  importing: string
  importedCount: (count: number) => string
  refresh: string
  noHosts: string
  noHostsHint: string
  folderNamePrompt: string
  renameFolderTitle: string
  renamePrompt: string
  deleteFolderTitle: string
  deleteHostTitle: string
  confirmDeleteFolder: (name: string) => string
  confirmDeleteHost: (name: string) => string
  connect: string
  openNewTab: string
  browseSFTP: string
  copyAddress: string
  duplicate: string
  edit: string
  delete: string
  moreActions: string
  rootFolder: string
  doubleClickHint: string
  copiedToast: (value: string) => string
  savedToast: (target: string) => string
  // Host dialog
  addHostTitle: string
  editHostTitle: string
  duplicateHostTitle: string
  displayName: string
  folder: string
  hostname: string
  port: string
  username: string
  authSection: string
  authPassword: string
  authPrivateKey: string
  password: string
  passwordSavedPlaceholder: string
  clearSaved: string
  privateKey: string
  privateKeySavedPlaceholder: string
  loadKeyFile: string
  passphrase: string
  passphraseSavedPlaceholder: string
  proxySection: string
  proxyNone: string
  proxySocks5: string
  proxyHttp: string
  proxyJump: string
  proxyHost: string
  proxyPort: string
  proxyUser: string
  proxyPass: string
  jumpHost: string
  selectJumpHost: string
  aiPolicy: string
  aiPolicyAskWrite: string
  aiPolicyReadOnly: string
  aiPolicyAllowAll: string
  aiPolicyDeny: string
  note: string
  notePlaceholder: string
  hostFingerprint: string
  resetHostKey: string
  testConnection: string
  testing: string
  testSuccess: (ms: number) => string
  cancel: string
  ok: string
  save: string
  saveAndConnect: string
  saving: string
  // Tabs & Terminal
  noOpenTabs: string
  noOpenTabsHint: string
  quickConnect: string
  newTabForHost: string
  reconnect: string
  searchTerminal: string
  searchPlaceholder: string
  disconnected: string
  connecting: string
  exited: (code: number) => string
  // SFTP & File Viewer
  sftpSelectHost: string
  sftpPathPlaceholder: string
  sftpPathHistory: string
  sftpNoPathHistory: string
  sftpUp: string
  sftpHome: string
  sftpShowHidden: string
  sftpNewFolder: string
  sftpUpload: string
  sftpDropHint: string
  sftpUploading: (pct: number) => string
  sftpUploadHistory: string
  sftpClearHistory: string
  sftpUploadDone: (name: string) => string
  sftpUploadFailed: (name: string, err: string) => string
  sftpFollowCwd: string
  sftpColName: string
  sftpColSize: string
  sftpColModified: string
  sftpColPermissions: string
  sftpColOwner: string
  sftpColGroup: string
  sftpEmptyDir: string
  sftpDownload: string
  sftpCopyPath: string
  sftpRename: string
  sftpEditFile: string
  sftpDeleteTitle: string
  sftpConfirmDelete: (name: string) => string
  sftpNewFolderPrompt: string
  sftpTruncatedNotice: string
  filePreviewMode: string
  fileEditMode: string
  fileLines: string
  fileUnsaved: string
  fileHighlighting: string
  fileLargePerfNotice: string
  fileLongLineNotice: (maxChars: number) => string
  fileForceHighlight: string
  fileWordWrap: string
  fileFind: string
  copyContent: string
  // Monitor & Processes
  monitorTitle: string
  monitorLatency: string
  monitorCPU: string
  monitorMemory: string
  monitorSwap: string
  monitorDisk: string
  monitorNetwork: string
  monitorLoad: string
  monitorUptime: string
  monitorEnable: string
  monitorCollapse: string
  monitorExpand: string
  monitorWaiting: string
  monitorProcesses: string
  monitorSortCPU: string
  monitorSortMem: string
  monitorColPID: string
  monitorColUser: string
  monitorColCPU: string
  monitorColMem: string
  monitorColRSS: string
  monitorColCommand: string
  monitorNoProcesses: string
}

export const defaultSSHLabels: SSHLabels = {
  title: "SSH",
  sessions: "Sessions",
  sftp: "SFTP",
  searchHosts: "Filter hosts...",
  newHost: "New SSH Host",
  newFolder: "New Folder",
  newSubfolder: "New Subfolder",
  importSSHConfig: "Import ~/.ssh/config",
  importing: "Importing...",
  importedCount: (count) => `Imported ${count} host(s)`,
  refresh: "Refresh",
  noHosts: "No SSH hosts yet",
  noHostsHint: "Add an SSH session or import from ~/.ssh/config to get started.",
  folderNamePrompt: "Folder name",
  renameFolderTitle: "Rename Folder",
  renamePrompt: "New name",
  deleteFolderTitle: "Delete Folder",
  deleteHostTitle: "Delete SSH Host",
  confirmDeleteFolder: (name) => `Delete folder "${name}"? Child folders and hosts will move up to its parent.`,
  confirmDeleteHost: (name) => `Delete SSH host "${name}"? Active terminals on this host will be closed.`,
  connect: "Connect",
  openNewTab: "Open New Tab",
  browseSFTP: "Open SFTP",
  copyAddress: "Copy Address",
  duplicate: "Duplicate",
  edit: "Edit",
  delete: "Delete",
  moreActions: "More actions",
  rootFolder: "(Root)",
  doubleClickHint: "Double-click to connect · Right-click for menu · Drag to move",
  copiedToast: (value) => `Copied: ${value}`,
  savedToast: (target) => `Saved: ${target}`,
  addHostTitle: "New SSH Host",
  editHostTitle: "Edit SSH Host",
  duplicateHostTitle: "Duplicate SSH Host",
  displayName: "Display Name",
  folder: "Folder",
  hostname: "Host / IP",
  port: "Port",
  username: "Username",
  authSection: "Authentication",
  authPassword: "Password",
  authPrivateKey: "Private Key",
  password: "Password",
  passwordSavedPlaceholder: "Saved on server (leave blank to keep)",
  clearSaved: "Clear saved",
  privateKey: "Private Key (PEM / OpenSSH)",
  privateKeySavedPlaceholder: "Saved on server (leave blank to keep)",
  loadKeyFile: "Load key file",
  passphrase: "Key Passphrase (optional)",
  passphraseSavedPlaceholder: "Saved on server (leave blank to keep)",
  proxySection: "Proxy / Bastion",
  proxyNone: "Direct (No Proxy)",
  proxySocks5: "SOCKS5 Proxy",
  proxyHttp: "HTTP CONNECT Proxy",
  proxyJump: "SSH Jump Host",
  proxyHost: "Proxy Host",
  proxyPort: "Proxy Port",
  proxyUser: "Proxy Username (optional)",
  proxyPass: "Proxy Password (optional)",
  jumpHost: "Jump Host",
  selectJumpHost: "Select a saved host...",
  aiPolicy: "AI Agent Policy",
  aiPolicyAskWrite: "Ask on write (Recommended)",
  aiPolicyReadOnly: "Read-only",
  aiPolicyAllowAll: "Allow all",
  aiPolicyDeny: "Deny AI access",
  note: "Note / Description",
  notePlaceholder: "e.g. Production API node, Nginx + Postgres",
  hostFingerprint: "Host Key Fingerprint (TOFU)",
  resetHostKey: "Reset stored host key on next connect",
  testConnection: "Test Connection",
  testing: "Testing...",
  testSuccess: (ms) => `Connected (${ms} ms)`,
  cancel: "Cancel",
  ok: "OK",
  save: "Save",
  saveAndConnect: "Save & Connect",
  saving: "Saving...",
  noOpenTabs: "No active SSH terminals",
  noOpenTabsHint: "Double-click a host in Sessions on the left, or pick a quick-connect host below.",
  quickConnect: "Quick Connect",
  newTabForHost: "New tab",
  reconnect: "Reconnect",
  searchTerminal: "Search terminal",
  searchPlaceholder: "Find in terminal...",
  disconnected: "Disconnected",
  connecting: "Connecting...",
  exited: (code) => `Exited (${code})`,
  sftpSelectHost: "Connect to a host or right-click a host to open SFTP.",
  sftpPathPlaceholder: "/remote/path",
  sftpPathHistory: "Path history",
  sftpNoPathHistory: "No visited paths yet",
  sftpUp: "Parent directory",
  sftpHome: "Home directory",
  sftpShowHidden: "Show hidden files",
  sftpNewFolder: "New folder",
  sftpUpload: "Upload",
  sftpDropHint: "Drop files here to upload via SFTP",
  sftpUploading: (pct) => `Uploading ${pct}%...`,
  sftpUploadHistory: "Uploads",
  sftpClearHistory: "Clear",
  sftpUploadDone: (name) => `Uploaded ${name}`,
  sftpUploadFailed: (name, err) => `Upload failed (${name}): ${err}`,
  sftpFollowCwd: "Follow terminal CWD",
  sftpColName: "Name",
  sftpColSize: "Size",
  sftpColModified: "Modified",
  sftpColPermissions: "Permissions",
  sftpColOwner: "Owner",
  sftpColGroup: "Group",
  sftpEmptyDir: "Directory is empty",
  sftpDownload: "Download",
  sftpCopyPath: "Copy Remote Path",
  sftpRename: "Rename",
  sftpEditFile: "View / Edit",
  sftpDeleteTitle: "Delete Remote Item",
  sftpConfirmDelete: (name) => `Delete "${name}" on remote server?`,
  sftpNewFolderPrompt: "New remote folder name",
  sftpTruncatedNotice: "File exceeds 2 MiB preview ceiling; showing truncated head.",
  filePreviewMode: "Highlight",
  fileEditMode: "Edit",
  fileLines: "lines",
  fileUnsaved: "Unsaved",
  fileHighlighting: "Highlighting...",
  fileLargePerfNotice: "Large or long-line file: syntax highlighting paused for 60fps virtualized viewing.",
  fileLongLineNotice: (maxChars) =>
    `Extreme single line detected (${maxChars.toLocaleString()} chars): preview is auto-chunked for smooth rendering. Copy/Download keeps original content.`,
  fileForceHighlight: "Enable highlight anyway",
  fileWordWrap: "Wrap",
  fileFind: "Find",
  copyContent: "Copy",
  monitorTitle: "Remote Monitoring",
  monitorLatency: "RTT",
  monitorCPU: "CPU",
  monitorMemory: "Memory",
  monitorSwap: "Swap",
  monitorDisk: "Disk",
  monitorNetwork: "Network",
  monitorLoad: "Load",
  monitorUptime: "Uptime",
  monitorEnable: "Monitor",
  monitorCollapse: "Collapse",
  monitorExpand: "Expand",
  monitorWaiting: "Sampling remote host telemetry...",
  monitorProcesses: "Top Processes",
  monitorSortCPU: "Sort by CPU",
  monitorSortMem: "Sort by Memory",
  monitorColPID: "PID",
  monitorColUser: "User",
  monitorColCPU: "CPU%",
  monitorColMem: "MEM%",
  monitorColRSS: "RSS",
  monitorColCommand: "Command",
  monitorNoProcesses: "No process data available",
}
