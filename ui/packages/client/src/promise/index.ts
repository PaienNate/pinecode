// Transitional entry point.
//
// Business code still imports this path while the screens adopt the generated
// contract client. Everything it names is ours: the types the heyapi SDK was
// generated with, and the client built on that SDK. Nothing here mirrors the
// OpenCode client this repository used to carry.

import type {
	LocationPublicInfo,
	ProjectUpdateRequestBody,
	PromptAgentAttachment,
	PromptFileAttachment,
	PromptSkillAttachment,
	SessionListData,
	SessionPermissionReplyRequestBody,
	SessionFormCancelData,
	SessionFormReplyData,
	SessionPermissionReplyData,
	SessionPromptData,
	SessionPromptRequestBody,
	ProjectUpdateData,
	LocationPublicRef,
	SessionStructuredError,
	TokenUsageInfo,
	FormInfo,
	ProjectListResponse,
} from "../heyapi/types.gen"

import type { IntegrationCommandConnectResponseBody, IntegrationOauthConnectResponseBody } from "../legacy-console-types"
import type { FlatInput } from "../heyapi-adapter/routes.gen"
import type { make } from "./client.js"
export * from "../heyapi/types.gen"
export * from "../legacy-console-types"
export { OpenCode } from "./client.js"
export * from "./errors.js"
export { mediaHashFromUri, withMediaRefs, type MediaRequestOptions, type MediaClient } from "./media.js"
export type { ClientOptions, RequestOptions } from "./client.js"

// Names the app still uses that the generated contract spells differently.
// Each is a projection of one contract type, not a second definition.
export type { OpenCodeEvent } from "./events.js"

/**
 * Where a prompt attachment's bytes come from.
 *
 * The contract publishes `Prompt.FileSource` as a union but no operation reaches
 * it as a component, so the generator emits `unknown` for `source`; these are its
 * two branches in Go.
 */
export type PromptFileSource = { readonly type: "inline" } | { readonly type: "uri"; readonly uri: string }

/** A prompt attachment: a file, an agent or a skill. */
export type PromptAttachment = PromptFileAttachment | PromptAgentAttachment | PromptSkillAttachment


/**
 * The flat input of a form reply: the path ids the adapter pulls out, plus the
 * reply body it sends.
 */
export type SessionFormReplyInput = SessionFormReplyData["path"] & SessionFormReplyData["body"]
/** The flat input that cancels a form: the path ids plus the optional `message` query. */
export type SessionFormCancelInput = SessionFormCancelData["path"] & NonNullable<SessionFormCancelData["query"]>
/** The body of `session.prompt`. */
export type SessionPromptInput = SessionPromptData["path"] & SessionPromptRequestBody
/** The body of `project.update`. */
export type ProjectUpdateInput = ProjectUpdateData["path"] & ProjectUpdateRequestBody
/** The 200 answer of `integration.oauth.connect`. */
export type IntegrationOauthConnectOutput = IntegrationOauthConnectResponseBody
/** The 200 answer of `integration.command.connect`. */
export type IntegrationCommandConnectOutput = IntegrationCommandConnectResponseBody
/** The path of `experimental.persistent.pty.connectToken`. */
export type ExperimentalPersistentPtyConnectTokenInput = { readonly ptyID: string }

/**
 * A Location the client refers to, which carries the workspace when one is open.
 *
 * The contract publishes `Location.Ref` for this but no operation reaches it as a
 * component, so the generator never emits the type; it mirrors the Go struct.
 */
export type LocationRef = { readonly directory: string; readonly workspaceID?: string }
/** The 200 answer of `location.get`. */
export type LocationGetOutput = LocationPublicInfo
/** The query of `location.get`. */
export type LocationGetInput = { location?: { directory?: string } }
/** The query of `session.list`. */
export type SessionListInput = FlatInput<SessionListData>
export type SessionApi = OpenCodeClient["session"]
export type { AgentListResponse as AgentListOutput, ModelListResponse as ModelListOutput, ProviderListResponse as ProviderListOutput } from "../heyapi/types.gen"
/** The body of `session.permission.reply`. */
export type PermissionReplyInput = SessionPermissionReplyData["path"] & SessionPermissionReplyRequestBody

/**
 * One piece of a tool's output.
 *
 * The contract publishes `Tool.Content` as a union but no operation reaches it,
 * so the generator never emits it; these two shapes are its branches in Go.
 */
export type ToolTextContent = { readonly type: "text"; readonly text: string }
export type ToolFileContent = {
	readonly type: "file"
	readonly mime: string
	readonly name?: string
	readonly uri: string
}
export type ToolContent = ToolTextContent | ToolFileContent

export type OpenCodeClient = ReturnType<typeof make>

// Wire shapes the screens still import by their own names. Restored from the
// baseline these screens were written against; the generated contract spells
// some of them differently.

export type JsonValue = null | boolean | number | string | Array<JsonValue> | { [key: string]: JsonValue }

export type FormValue = string | number | boolean | Array<string>

export type FormAnswer = { [x: string]: FormValue }

export type SessionStatus =
  | { type: "idle" }
  | {
      type: "retry"
      attempt: number
      message: string
      action?: { reason: string; provider: string; title: string; message: string; label: string; link?: string }
      next: number
    }
  | { type: "busy" }

export type ShellOutputInput = {
  readonly id: string
  readonly location?: { readonly directory?: string | undefined } | undefined
  readonly cursor?: number | undefined
  readonly limit?: number | undefined
}

export type ShellOutputOutput = {
  location: LocationPublicRef
  data: { output: string; cursor: number; size: number; truncated: boolean }
}

export type SessionStepFailed = {
  id: string
  created: number
  metadata?: Record<string, unknown>
  type: "session.step.failed"
  durable: { aggregateID: string; seq: number; version: 1 }
  location?: LocationRef
  data: {
    sessionID: string
    assistantMessageID: string
    error: SessionStructuredError
    finish?: "content-filter"
    rawFinish?: string
    native?: Record<string, unknown>
    cost?: number
    tokens?: TokenUsageInfo
    snapshot?: string
    files?: string[]
  }
}


/** The 200 answer of `project.list`, named as the screens name it. */
export type ProjectListOutput = ProjectListResponse

/** A form's payload as the `form.created` event carries it. */
export type FormCreated = { data: { form: FormInfo } }

/** A form the store keeps together with the location it was created in. */
export type FormWithLocation = FormInfo & { location?: LocationPublicRef }

/**
 * A plugin as its screens read it.
 *
 * The contract retired the plugin surface, so nothing generates this shape any
 * more; the GUI plugin host still describes one, permissively: only the fields
 * those screens actually read are named.
 */
export type PluginInfo = {
  id?: string
  source: { type: string }
  state: { status: string }
  features: { gui?: boolean; rpc?: boolean; server?: boolean; tui?: boolean }
}
