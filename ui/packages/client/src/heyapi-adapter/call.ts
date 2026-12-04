// Generic caller behind the contract adapter.
//
// The UI passes one flat object per call (`{ sessionID, agent }`), while the
// generated heyapi SDK wants the request split into path, query and body. The
// route table says which parameter names belong where, so the split happens
// here once instead of in every call site.

import * as sdk from "../heyapi/sdk.gen"
import { ClientError } from "../client-error.js"
import type { Route } from "./routes.gen"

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
		if (value !== undefined && value !== null) path[key] = String(value)
	}

	const query: Record<string, unknown> = {}
	const grouped = new Set<string>()
	for (const key of route.query) {
		const match = bracketed.exec(key)
		if (match) {
			const nested = input[match[1]] as Record<string, unknown> | undefined
			const value = nested?.[match[2]]
			if (value !== undefined && value !== null) query[key] = value
			grouped.add(match[1])
			continue
		}
		if (input[key] !== undefined) query[key] = input[key]
	}

	let body: unknown
	if (route.body) {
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
): Promise<T> {
	const fn = (sdk as unknown as Record<string, (options: unknown) => Promise<Result<T>>>)[route.op]
	if (!fn) throw new ContractError(route.op, `no generated function named ${route.op}`)

	let result: Result<T>
	try {
		result = await fn({ ...split(route, input), headers: options.headers, signal: options.signal })
	} catch (cause) {
		if (cause instanceof ClientError) throw cause
		// The request never produced an answer: DNS, connection refused, an aborted fetch.
		throw new ClientError("Transport", { cause })
	}
	if (result.error !== undefined) {
		throw new ContractError(route.op, result.error, result.response?.status)
	}

	// The contract answers a single value inside `{ data }`; a page keeps its
	// cursor beside `data` and callers read both, so only the single-value
	// envelope is unwrapped here. Doing it once, in the transport, keeps every
	// call site working with the payload rather than the wrapper.
	if (route.unwrap) {
		const wrapped = result.data as { data?: unknown } | undefined
		return wrapped?.data as T
	}

	return result.data as T
}
