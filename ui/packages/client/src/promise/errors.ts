// How callers tell one contract error from another.
//
// The server answers a failed call with an `_tag`-tagged JSON body, but the
// contract documents every error response as the same `ErrorModel`, so the tag
// is the only thing that identifies it. These predicates read that tag through
// the ContractError the adapter throws.
//
// The shapes below mirror the `*Encoded` structs in api/contract: the server
// writes `_tag`, `message` and the fields its error carries.

import { ContractError } from "../heyapi-adapter/index.js"
import { ClientError } from "../client-error.js"

export { ClientError, type ClientErrorReason } from "../client-error.js"

/** The fields every contract error carries. */
export type EncodedError<Tag extends string> = { readonly _tag: Tag; readonly message: string }

export type InvalidRequestError = EncodedError<"InvalidRequestError"> & { readonly kind?: string; readonly field?: string }
export type UnauthorizedError = EncodedError<"UnauthorizedError">
export type ForbiddenError = EncodedError<"ForbiddenError">
export type ServiceUnavailableError = EncodedError<"ServiceUnavailableError"> & { readonly service?: string }
export type LocationNotFoundError = EncodedError<"LocationNotFoundError"> & {
	readonly location: { readonly directory: string }
}
export type SessionNotFoundError = EncodedError<"SessionNotFoundError"> & { readonly sessionID: string }
export type SessionBusyError = EncodedError<"SessionBusyError"> & { readonly sessionID: string }
export type MessageNotFoundError = EncodedError<"MessageNotFoundError"> & { readonly messageID: string }
export type PermissionNotFoundError = EncodedError<"PermissionNotFoundError"> & { readonly requestID: string }
export type FormNotFoundError = EncodedError<"FormNotFoundError"> & { readonly id: string }
export type FormAlreadySettledError = EncodedError<"FormAlreadySettledError"> & { readonly id: string }
export type FileNotFoundError = EncodedError<"FileNotFoundError"> & { readonly path: string }
export type ShellNotFoundError = EncodedError<"ShellNotFoundError"> & {
	readonly shellID?: string
	readonly id?: string
}
export type RpcError = EncodedError<"RpcError"> & { readonly type: string; readonly data?: unknown }
export type RpcInternalError = EncodedError<"RpcInternalError">

/** tagOf reads the contract's error tag through whatever wrapper carries it. */
function tagOf(value: unknown): string | undefined {
	const payload = value instanceof ContractError ? value.detail : value
	if (typeof payload !== "object" || payload === null || !("_tag" in payload)) return undefined
	const tag = (payload as { _tag?: unknown })._tag
	return typeof tag === "string" ? tag : undefined
}

// Narrowing to EncodedError<Tag> alone would drop the payload a tagged error
// carries (sessionID, formID, path, ...), so each guard names the full type it
// proves: the bare tag by default, a richer exported type where one exists.
const tagged =
	<Tag extends string, Narrow extends EncodedError<Tag> = EncodedError<Tag>>(tag: Tag) =>
	(value: unknown): value is Narrow =>
		tagOf(value) === tag

function statusOf(value: unknown): number | undefined {
	if (value instanceof ContractError) return value.status
	if (value instanceof ClientError && value.reason === "UnexpectedStatus") {
		const cause = value.cause as { status?: unknown } | undefined
		if (typeof cause?.status === "number") return cause.status
	}
	return undefined
}

/** The request itself was malformed. */
export function isInvalidRequestError(value: unknown): value is InvalidRequestError {
	if (tagOf(value) === "InvalidRequestError") return true
	const status = statusOf(value)
	return status === 400 || status === 422
}
/** The caller's token was missing or expired. */
export function isUnauthorizedError(value: unknown): value is UnauthorizedError {
	return tagOf(value) === "UnauthorizedError" || statusOf(value) === 401
}
/** The caller may not do this here. */
export function isForbiddenError(value: unknown): value is ForbiddenError {
	return tagOf(value) === "ForbiddenError" || statusOf(value) === 403
}
/** The named directory is not one this server knows. */
export const isLocationNotFoundError = tagged<"LocationNotFoundError", LocationNotFoundError>("LocationNotFoundError")
/** The server is up but the feature behind it is not. */
export function isServiceUnavailableError(value: unknown): value is ServiceUnavailableError {
	return tagOf(value) === "ServiceUnavailableError" || statusOf(value) === 503
}
/** No session with that id. */
export const isSessionNotFoundError = tagged<"SessionNotFoundError", SessionNotFoundError>("SessionNotFoundError")
/** The session is already running a turn. */
export const isSessionBusyError = tagged<"SessionBusyError", SessionBusyError>("SessionBusyError")
/** No message with that id in the session. */
export const isMessageNotFoundError = tagged<"MessageNotFoundError", MessageNotFoundError>("MessageNotFoundError")
/** No permission request with that id. */
export const isPermissionNotFoundError = tagged<"PermissionNotFoundError", PermissionNotFoundError>("PermissionNotFoundError")
/** No form with that id. */
export const isFormNotFoundError = tagged<"FormNotFoundError", FormNotFoundError>("FormNotFoundError")
/** The form was already answered or cancelled. */
export const isFormAlreadySettledError = tagged<"FormAlreadySettledError", FormAlreadySettledError>("FormAlreadySettledError")
/** No shell with that id. */
export const isShellNotFoundError = tagged<"ShellNotFoundError", ShellNotFoundError>("ShellNotFoundError")
/** No file at that path. */
export const isFileNotFoundError = tagged<"FileNotFoundError", FileNotFoundError>("FileNotFoundError")
/** The plugin's RPC method failed with an error it declares. */
export const isRpcError = tagged<"RpcError", RpcError>("RpcError")
/** The plugin's RPC method failed with an error it does not declare. */
export const isRpcInternalError = tagged("RpcInternalError")
