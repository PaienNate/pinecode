import { encodeFilePath } from "@opencode/util/path"
import { uuid } from "@opencode/util/uuid"
import type { ServerApi } from "@/runtime/server/api"
import { resolveBlobUrl } from "@/runtime/persistence/drafts"
import type { ImageAttachmentPart } from "../state"

/** Send a small file reference in the prompt; keep the draft bytes until admission succeeds. */
export async function uploadImage(api: ServerApi, directory: string, image: ImageAttachmentPart, abort: AbortSignal) {
  const signal = AbortSignal.any([abort, AbortSignal.timeout(60_000)])
  const url = await resolveBlobUrl(image.blob)
  if (!url) throw new Error(`Attachment ${image.filename} has no stored bytes`)
  const response = await fetch(url, { signal })
  if (!response.ok) throw new Error(`Attachment ${image.filename}: ${response.status}`)
  const blob = await response.blob()
  const info = await api.server.info(undefined, { signal })
  const name = image.filename.split(/[\\/]/).at(-1) || "image"
  const result = await api.experimental.fs.write({ location: { directory }, path: `${info.paths.tmp}/uploads/${uuid()}/${name}`, payload: blob }, { signal })
  return `file://${encodeFilePath(result.data.path)}`
}
