import { useMutation, useQuery, useQueryClient } from "@tanstack/solid-query"
import { createMemo, type Accessor } from "solid-js"
import { createApiForServer } from "@/runtime/server/api"
import { ServerConnection, useServers } from "@/runtime/server/registry"

export type ToolboxSettingsState = {
  ssh: boolean
  redis: boolean
  mqtt: boolean
}

export type ToolboxApiClient = ReturnType<typeof createApiForServer>

const DEFAULT_SETTINGS: ToolboxSettingsState = {
  ssh: true,
  redis: false,
  mqtt: false,
}

export const TOOLBOX_QUERY_PREFIX = ["toolbox.settings"] as const

export function toolboxQueryKey(serverKey: string) {
  return [...TOOLBOX_QUERY_PREFIX, serverKey] as const
}

export function usePrimaryServerApi() {
  const servers = useServers()
  const primary = createMemo(() => servers.list[0])
  const serverKey = createMemo(() => {
    const conn = primary()
    return conn ? ServerConnection.key(conn) : "local"
  })
  const api = createMemo(() => {
    const conn = primary()
    const http = conn ? ServerConnection.http(conn) : undefined
    return http ? createApiForServer({ server: http }) : undefined
  })
  return { servers, primary, serverKey, api }
}

export function useToolboxSettings(options?: {
  serverKey?: Accessor<string>
  api?: Accessor<ToolboxApiClient | undefined>
}) {
  const queryClient = useQueryClient()
  const fallback = usePrimaryServerApi()
  const serverKey = () => options?.serverKey?.() ?? fallback.serverKey()
  const api = () => (options?.api ? options.api() : fallback.api())

  const query = useQuery(() => {
    const client = api()
    const key = serverKey()
    return {
      queryKey: toolboxQueryKey(key),
      enabled: Boolean(client),
      staleTime: 30_000,
      queryFn: async (): Promise<ToolboxSettingsState> => {
        if (!client) return DEFAULT_SETTINGS
        const data = await client.toolbox.settings.get()
        return {
          ssh: Boolean(data.ssh),
          redis: Boolean(data.redis),
          mqtt: Boolean(data.mqtt),
        }
      },
    }
  })

  const mutation = useMutation(() => ({
    mutationFn: async (patch: Partial<ToolboxSettingsState>): Promise<ToolboxSettingsState> => {
      const client = api()
      if (!client) throw new Error("server is not connected")
      const data = await client.toolbox.settings.update(patch)
      return {
        ssh: Boolean(data.ssh),
        redis: Boolean(data.redis),
        mqtt: Boolean(data.mqtt),
      }
    },
    onMutate: async (patch) => {
      const key = toolboxQueryKey(serverKey())
      await queryClient.cancelQueries({ queryKey: TOOLBOX_QUERY_PREFIX })
      const previous = queryClient.getQueryData<ToolboxSettingsState>(key) ?? DEFAULT_SETTINGS
      queryClient.setQueryData<ToolboxSettingsState>(key, { ...previous, ...patch })
      return { previous, key }
    },
    onError: (_err, _patch, ctx) => {
      if (ctx) {
        queryClient.setQueryData(ctx.key, ctx.previous)
      }
    },
    onSuccess: (data) => {
      queryClient.setQueryData(toolboxQueryKey(serverKey()), data)
      void queryClient.invalidateQueries({ queryKey: TOOLBOX_QUERY_PREFIX })
    },
  }))

  const settings = createMemo<ToolboxSettingsState>(() => {
    if (query.isPending) return DEFAULT_SETTINGS
    return query.data ?? DEFAULT_SETTINGS
  })

  return {
    settings,
    isPending: () => query.isPending,
    isSaving: () => mutation.isPending,
    update: (patch: Partial<ToolboxSettingsState>) => mutation.mutateAsync(patch),
  }
}
