import "@xterm/xterm/css/xterm.css"
import "./theme.css"

export { SSHWorkspace } from "./workspace"
export {
  CodeMirrorEditor,
  analyzeTextMetrics,
  chunkLongLinesForPreview,
  type CodeMirrorEditorHandle,
  type CodeMirrorEditorProps,
  type TextMetrics,
} from "./code-editor"
export { defaultSSHLabels, type SSHLabels } from "./labels"
export type {
  SSHAIPolicy,
  SSHAuthType,
  SSHFolder,
  SSHHighlightFn,
  SSHHighlightResult,
  SSHHighlightToken,
  SSHHost,
  SSHHostUpsert,
  SSHMetrics,
  SSHProcess,
  SSHProxyType,
  SSHSFTPEntry,
  SSHSFTPListResult,
  SSHSFTPReadResult,
  SSHShell,
  SSHShellStatus,
  SSHTestResult,
  SSHTransport,
  SSHUploadProgress,
} from "./types"
