import { getFilename } from "@opencode/util/path"
import type { MountedSession } from "@opencode/plugin/gui"

/**
 * Downloads any workspace file (text, image, PDF, audio, video, Office doc,
 * archive, or arbitrary binary) as raw bytes via `fs.read`.
 */
export async function downloadWorkspaceFile(
  session: MountedSession,
  root: string,
  targetPath: string,
  fallbackText?: string,
): Promise<void> {
  const name = getFilename(targetPath) || "download"
  let blob: Blob

  if (targetPath.startsWith("skill://") || targetPath.startsWith("/builtin/")) {
    blob = new Blob([fallbackText ?? ""], { type: "application/octet-stream" })
  } else {
    const bytes = await session.server.client.fs.read({
      path: targetPath,
      location: { directory: root },
    })

    blob = new Blob([bytes], { type: "application/octet-stream" })
  }

  const url = URL.createObjectURL(blob)
  const link = document.createElement("a")
  link.href = url
  link.download = name
  document.body.appendChild(link)
  link.click()
  link.remove()
  window.setTimeout(() => URL.revokeObjectURL(url), 60_000)
}
