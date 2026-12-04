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
export type PermissionNotFoundError = EncodedError<"PermissionNotFoundError"> & { readonly permissionID: string }
export type FormNotFoundError = EncodedError<"FormNotFoundError"> & { readonly formID: string }
export type FormAlreadySettledError = EncodedError<"FormAlreadySettledError"> & { readonly formID: string }
export type FileNotFoundError = EncodedError<"FileNotFoundError"> & { readonly path: string }
export type ShellNotFoundError = EncodedError<"ShellNotFoundError"> & { readonly shellID: string }
export type RpcError = EncodedError<"RpcError"> & { readonly type: string; readonly data?: unknown }
export type RpcInternalError = EncodedError<"RpcInternalError">

/** tagOf reads the contract's error tag through whatever wrapper carries it. */
function tagOf(value: unknown): string | undefined {
	const payload = value instanceof ContractError ? value.detail : value
	if (typeof payload !== "object" || payload === null || !("_tag" in payload)) return undefined
	const tag = (payload as { _tag?: unknown })._tag
	return typeof tag === "string" ? tag : undefined
}

const tagged =
	<Tag extends string>(tag: Tag) =>
	(value: unknown): value is EncodedError<Tag> =>
		tagOf(value) === tag

/** The request itself was malformed. */
export const isInvalidRequestError = tagged("InvalidRequestError")
/** The caller's token was missing or expired. */
export const isUnauthorizedError = tagged("UnauthorizedError")
/** The caller may not do this here. */
export const isForbiddenError = tagged("ForbiddenError")
/** The named directory is not one this server knows. */
export const isLocationNotFoundError = tagged("LocationNotFoundError")
/** The server is up but the feature behind it is not. */
export const isServiceUnavailableError = tagged("ServiceUnavailableError")
/** No session with that id. */
export const isSessionNotFoundError = tagged("SessionNotFoundError")
/** The session is already running a turn. */
export const isSessionBusyError = tagged("SessionBusyError")
/** No message with that id in the session. */
export const isMessageNotFoundError = tagged("MessageNotFoundError")
/** No permission request with that id. */
export const isPermissionNotFoundError = tagged("PermissionNotFoundError")
/** No form with that id. */
export const isFormNotFoundError = tagged("FormNotFoundError")
/** The form was already answered or cancelled. */
export const isFormAlreadySettledError = tagged("FormAlreadySettledError")
/** No shell with that id. */
export const isShellNotFoundError = tagged("ShellNotFoundError")
/** No file at that path. */
export const isFileNotFoundError = tagged("FileNotFoundError")
/** The plugin's RPC method failed with an error it declares. */
export const isRpcError = tagged("RpcError")
/** The plugin's RPC method failed with an error it does not declare. */
export const isRpcInternalError = tagged("RpcInternalError")
