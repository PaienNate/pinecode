// Generic caller behind the contract adapter.
//
// The UI passes one flat object per call (`{ sessionID, agent }`), while the
// generated heyapi SDK wants the request split into path, query and body. The
// route table says which parameter names belong where, so the split happens
// here once instead of in every call site.

import { invokeConsole, type consoleRoutes } from "../legacy-console"
import * as sdk from "../heyapi/sdk.gen"
import { ClientError } from "../client-error.js"
import type { Client } from "@hey-api/client-fetch"
import type { Route } from "./routes.gen"

/** True for a value whose `String()` form is its own text, not `[object Object]`. */
const isText = (value: unknown): value is string | number | boolean | bigint | symbol | null | undefined =>
  value === null || typeof value !== "object"


/** What the fetch client resolves to; `error` is set for non-2xx answers. */
type Result<T> = { data?: T; error?: unknown; response?: Response }

/** ContractError carries an operation id and the server's error body. */
export class ContractError extends Error {
	readonly op: string
	readonly status?: number
	readonly detail: unknown

	constructor(op: string, detail: unknown, status?: number) {
		super(`${op} failed${status ? ` with status ${status}` : ""}`)
		this.name = "ContractError"
		this.op = op
		this.detail = detail
		this.status = status
		if (detail && typeof detail === "object") {
			const payload = detail as Record<string, unknown>
			const name = payload._tag ?? payload.name
			const data = payload.data as { message?: unknown } | undefined
			let message = payload.message ?? payload.detail ?? data?.message
			if (Array.isArray(payload.errors) && payload.errors.length > 0) {
				const items = payload.errors
					.map((entry) => {
						if (!entry || typeof entry !== "object") return ""
						const rec = entry as { location?: unknown; message?: unknown }
						const msg = typeof rec.message === "string" ? rec.message : ""
						const loc = typeof rec.location === "string" ? rec.location : ""
						return loc && msg ? `${loc}: ${msg}` : msg || loc
					})
					.filter(Boolean)
				if (items.length > 0) {
					message = typeof message === "string" && message ? `${message} (${items.join("; ")})` : items.join("; ")
				}
			}
			if (typeof name === "string") this.name = name
			if (typeof message === "string") this.message = message
			for (const key of ["_tag", "sessionID", "messageID", "requestID", "id", "path", "location", "shellID", "kind", "field", "service", "type", "data"]) {
				if (Object.hasOwn(payload, key)) Object.defineProperty(this, key, { value: payload[key], enumerable: true })
			}
			if (payload._tag === "ShellNotFoundError" && !Object.hasOwn(payload, "shellID") && typeof payload.id === "string") {
				Object.defineProperty(this, "shellID", { value: payload.id, enumerable: true })
			}
		}
	}
}

/** A query parameter shaped as group[child] is sent as location[directory]. */
const bracketed = /^([A-Za-z0-9_]+)\[([A-Za-z0-9_]+)\]$/

/**
 * split turns the flat input into the three parts the SDK expects.
 *
 * Path parameters are always present (the path would not match without them).
 * A bracketed query parameter is read from the nested object the UI passes, so
 * `{ location: { directory } }` becomes `location[directory]=...`.
 */
export function split(route: Route, input: Record<string, unknown>) {
	const path: Record<string, string> = {}
	for (const key of route.path) {
		const value = input[key]
		if (value === undefined || value === null) continue
		path[key] = isText(value) ? String(value) : ""
	}

	const query: Record<string, unknown> = {}
	const grouped = new Set<string>()
	const queryKeys = new Set(route.query)
	const nestedKeys = new Map<string, Map<string, string>>()
	for (const key of route.query) {
		const match = bracketed.exec(key)
		if (!match) continue
		grouped.add(match[1])
		const fields = nestedKeys.get(match[1]) ?? new Map<string, string>()
		fields.set(match[2], key)
		nestedKeys.set(match[1], fields)
	}
	for (const [key, value] of Object.entries(input)) {
		const fields = nestedKeys.get(key)
		if (fields) {
			if (value == null || typeof value !== "object") continue
			for (const [field, item] of Object.entries(value)) {
				const wireKey = fields.get(field)
				if (wireKey && item != null) query[wireKey] = item
			}
		} else if (queryKeys.has(key) && !bracketed.test(key) && value !== undefined) {
			query[key] = value === null && key === "parentID" ? "null" : value
		}
	}

	let body: unknown
	if (route.binaryInput) {
		body = input.payload
	} else if (route.body) {
		const reserved = new Set([...route.path, ...route.query, ...grouped])
		const fields: Record<string, unknown> = {}
		for (const [key, value] of Object.entries(input)) {
			if (reserved.has(key)) continue
			fields[key] = value
		}
		body = fields
	}

	return {
		path: Object.keys(path).length > 0 ? path : undefined,
		query: Object.keys(query).length > 0 ? query : undefined,
		body,
	}
}

/**
 * call invokes one operation named by the route table and returns its body.
 *
 * A 204 (the contract's "no content" answer) resolves to undefined, which the
 * adapter types as the operation's response type.
 */
export async function call<T>(
	route: Route,
	input: Record<string, unknown> = {},
	options: { headers?: HeadersInit; signal?: AbortSignal } = {},
	client?: Client,
	legacy?: (typeof consoleRoutes)[keyof typeof consoleRoutes],
): Promise<T> {
	const fn = (sdk as unknown as Record<string, (options: unknown) => Promise<Result<T>>>)[route.op]
	if (!fn && !(legacy && client)) throw new ContractError(route.op, `no generated function named ${route.op}`)

	let result: Result<T>
	try {
		const request = {
			client, ...split(route, input), headers: options.headers, signal: options.signal,
			...(route.binaryInput ? { bodySerializer: null } : {}),
			...(route.binaryOutput ? { parseAs: "arrayBuffer" } : {}),
		}
		result = legacy && client ? await invokeConsole(client, legacy, request) as Result<T> : await fn(request)
	} catch (cause) {
		if (cause instanceof ClientError) throw cause
		// The request never produced an answer: DNS, connection refused, an aborted fetch.
		throw new ClientError("Transport", { cause })
	}
	if (result.error !== undefined) {
		const status = result.response?.status
		if (status === 401 && typeof globalThis.dispatchEvent === "function" && typeof CustomEvent === "function") {
			globalThis.dispatchEvent(new CustomEvent("pinecode:unauthorized"))
		}
		const error = result.error
		const structured = error !== null && typeof error === "object" && Object.keys(error).length > 0
		if (status && status >= 500 && !structured) {
			throw new ClientError("UnexpectedStatus", { cause: { status }, detail: String(status) })
		}
		throw new ContractError(route.op, error, status)
	}
	const contentType = result.response?.headers.get("content-type")?.split(";", 1)[0]
	if (!route.binaryOutput && result.response?.status !== 204 && contentType && !contentType.endsWith("/json") && !contentType.endsWith("+json")) {
		throw new ClientError("UnsupportedContentType", { detail: contentType })
	}

	// The contract answers a single value inside `{ data }`; a page keeps its
	// cursor beside `data` and callers read both, so only the single-value
	// envelope is unwrapped here. Doing it once, in the transport, keeps every
	// call site working with the payload rather than the wrapper.
	if (route.binaryOutput) {
		if (result.response?.headers.get("Content-Length") === "0") return new Uint8Array(0) as T
		if (!(result.data instanceof ArrayBuffer)) throw new ClientError("MalformedResponse")
		return new Uint8Array(result.data) as T
	}
	if (route.unwrap) {
		const wrapped = result.data as { data?: unknown } | undefined
		return wrapped?.data as T
	}

	return result.data as T
}
