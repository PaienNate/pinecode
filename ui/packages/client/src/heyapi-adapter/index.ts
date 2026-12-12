// The contract client the UI calls.
//
// It exists so business code never imports the generated SDK directly: the
// namespaces below are the same ones the app already uses (session.message.list,
// file.read, ...), while the wire calls go through the generated heyapi client.
// Regenerating from a changed contract therefore touches no screen code.
//
//   import { createApi } from "@opencode/client/heyapi-adapter"
//   const api = createApi({ baseUrl: "http://localhost:4007" })
//   const session = await api.session.get({ sessionID: "ses_1" })

import { createClient, createConfig } from "@hey-api/client-fetch"
import { consoleRoutes, type ConsoleApi } from "../legacy-console"
import { call } from "./call"
import { routes, type ContractApi } from "./routes.gen"

export type { ContractApi }
export { ContractError, call } from "./call"
export type { Route, RouteKey } from "./routes.gen"
export type {
	CallOptions,
	FlatInput,
	Operation,
	OperationMutationOptions,
	OperationQueryKey,
	OperationQueryKeyPrefix,
	OperationQueryKeyWithInput,
	OperationQueryOptions,
} from "./types"

/** ApiConfig is how a caller points the client at one server. */
export type ApiConfig = {
	/** Origin prefix for every request, for example http://localhost:4007. */
	baseUrl?: string
	/** Headers sent with every request, such as an authorization token. */
	headers?: Record<string, string>
	/** Transport override, for a caller that supplies its own fetch. */
	fetch?: typeof globalThis.fetch
}

/** Keep a deployment prefix, but do not inherit page queries or fragments. */
export function apiBaseUrl(value: string) {
	return value.split(/[?#]/, 1)[0].replace(/\/+$/, "")
}

/**
 * createApi returns the namespaced client backed by the generated SDK.
 *
 * The tree is built from the route table, so adding an operation to the
 * contract makes it appear here without touching this file.
 */
export function createApi(config?: ApiConfig, compatibility?: false): ContractApi
export function createApi(config: ApiConfig, compatibility: true): ContractApi & ConsoleApi
export function createApi(config: ApiConfig = {}, compatibility = false) {
	const normalizedBaseUrl = apiBaseUrl(config.baseUrl ?? "")
	const client = createClient(createConfig({
		baseUrl: normalizedBaseUrl,
		headers: config.headers,
		querySerializer(query) {
			const params = new URLSearchParams()
			for (const [key, value] of Object.entries(query)) {
				if (value === undefined || value === null) continue
				for (const item of Array.isArray(value) ? value : [value]) params.append(key, String(item))
			}
			return params.toString()
		},
		fetch: config.fetch ?? globalThis.fetch,
	}))

	const api: Record<string, unknown> = {}
	for (const [key, route] of Object.entries({ ...routes, ...(compatibility ? consoleRoutes : {}) })) {
		const parts = key.split(".")
		let node = api
		for (const part of parts.slice(0, -1)) {
			if (typeof node[part] !== "object" || node[part] === null) node[part] = {}
			node = node[part] as Record<string, unknown>
		}
		const noInput = !route.path.length && !route.query.length && !route.body
		const invoke = (
			input?: unknown,
			options?: { headers?: HeadersInit; signal?: AbortSignal },
		) => {
			const requestOptions = options ?? (noInput ? input as typeof options : undefined)
			return call(route, (input ?? {}) as Record<string, unknown>, requestOptions, client, "method" in route ? route : undefined)
		}
		const queryKey = (input?: unknown) =>
			noInput || input === undefined ? ([normalizedBaseUrl, key] as const) : ([normalizedBaseUrl, key, input] as const)
		const queryOptions = (input?: unknown, options?: { headers?: HeadersInit; signal?: AbortSignal }) => {
			const reqOptions = noInput ? (input as { headers?: HeadersInit; signal?: AbortSignal } | undefined) : options
			const reqInput = noInput ? undefined : input
			return {
				queryKey: queryKey(reqInput),
				queryFn: ({ signal }: { signal: AbortSignal }) =>
					noInput
						? invoke({ ...reqOptions, signal: reqOptions?.signal ?? signal })
						: invoke(reqInput, { ...reqOptions, signal: reqOptions?.signal ?? signal }),
			}
		}
		const mutationOptions = (options?: { headers?: HeadersInit; signal?: AbortSignal }) => ({
			mutationKey: [normalizedBaseUrl, key] as const,
			mutationFn: (input?: unknown) => (noInput ? invoke(options) : invoke(input, options)),
		})
		Object.defineProperties(invoke, {
			queryKey: { value: queryKey },
			queryOptions: { value: queryOptions },
			mutationOptions: { value: mutationOptions },
		})
		node[parts[parts.length - 1]] = invoke
	}

	return api as unknown as ContractApi
}
