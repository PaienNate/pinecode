export function terminalWSURL(serverUrl: string, terminalID: string): string {
  const base = serverUrl.trim() || (typeof window !== "undefined" ? window.location.origin : "http://127.0.0.1:4007")
  const resolved = new URL(`/api/terminal/ws/${encodeURIComponent(terminalID)}`, base)
  resolved.protocol = resolved.protocol === "https:" ? "wss:" : "ws:"
  return resolved.toString()
}
