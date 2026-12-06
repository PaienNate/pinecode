// The one error a call produces before the server can answer.
//
// It lives outside `promise/` because the transport layer raises it: a request
// that never reached the server is not the contract's error, and the two must not
// be confused.

export type ClientErrorReason =
	| "Transport"
	| "UnexpectedStatus"
	| "UnsupportedContentType"
	| "MalformedResponse"
	| "SseEventTooLarge"

/** ClientError says the call failed before the server could answer it. */
export class ClientError extends Error {
	override readonly name = "ClientError"

	constructor(
		readonly reason: ClientErrorReason,
		options?: ErrorOptions & { readonly detail?: string | null },
	) {
		const detail = options?.detail ?? (options?.cause instanceof Error ? options.cause.message : undefined)
		super(detail ? `${reason}: ${detail}` : reason, options)
	}
}
