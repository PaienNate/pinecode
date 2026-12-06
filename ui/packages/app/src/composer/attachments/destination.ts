import type { Accessor } from "solid-js"
import { useServer } from "@/runtime/server/current"
import { useServerSDK } from "@/runtime/server/client"
import { createApiForServer } from "@/runtime/server/api"
import { progressFetch } from "@/runtime/server/upload-progress"
import { uuid } from "@opencode/util/uuid"
import { useWorkspaceLocation } from "@/workspaces/location"
import type { ComposerControls } from "../adapter"

// Where a prompt is headed: the model that reads it and the server that runs its tools.
export type AttachmentDestination = {
  /** Input modalities the selected model reads natively. */
  input: { image: boolean; pdf: boolean }
  /** The server shares the client's filesystem, so an attachment's source path resolves as-is. */
  local: boolean
  /** Streams a file into the server's temporary directory and returns its absolute path there. */
  upload: (file: File, report: (loaded: number) => void, signal: AbortSignal) => Promise<string>
}

export function useAttachmentDestination(controls: Accessor<ComposerControls>) {
  const server = useServer()
  const sdk = useServerSDK()
  const location = useWorkspaceLocation()

  return (): AttachmentDestination => ({
    input: controls().model.selection.current()?.capabilities.input ?? { image: false, pdf: false },
    local: server.isLocal,
    upload: async (file, report, signal) => {
      const info = await sdk.api.server.info({ signal })
      const api = createApiForServer({ server: sdk.http, fetch: progressFetch(report) })

      // One directory per upload keeps the original filename without collisions; the server
      // normalizes the separators and returns the resolved path.
      const written = await api.experimental.fs.write(
        {
          location: { directory: location().directory },
          path: `${info.paths.tmp}/uploads/${uuid()}/${file.name}`,
          payload: file,
        },
        { signal },
      )

      return written.data.path
    },
  })
}
