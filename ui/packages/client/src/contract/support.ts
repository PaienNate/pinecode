// The few names business code imports that the generator cannot produce.
//
// types.gen.ts is generated from ui/openapi.json and covers the schemas as the
// contract names them. What is left here is either a shape the generator only
// emits per operation (an input/output pair), a closed union the spec leaves
// open, or a type a hand-written package owns.

import type { ShellOutputResponse } from "./types.gen"
import type { ContractApi } from "../heyapi-adapter/routes.gen"

/** A JSON value, as a free-form field carries it. */
export type JsonValue = null | boolean | number | string | JsonValue[] | { [key: string]: JsonValue }

/**
 * Whether a session is working, and how.
 *
 * The contract reports it inside session and event payloads; the composer reads
 * it to decide between an idle composer, a spinner and a retry countdown.
 */
export type SessionStatus =
  | { type: "idle" }
  | { type: "busy" }
  | {
      type: "retry"
      attempt: number
      message: string
      action?: { reason: string; provider: string; title: string; message: string; label: string; link?: string }
      next: number
    }

/** What shell.output takes: the shell to read, and how much of it. */
export type ShellOutputInput = {
  readonly id: string
  readonly location?: { readonly directory?: string | undefined } | undefined
  readonly cursor?: number | undefined
  readonly limit?: number | undefined
}

/** What shell.output answers. */
export type ShellOutputOutput = ShellOutputResponse

/** Every event the stream can deliver. */
export type { V2Event as OpenCodeEvent } from "./types.gen"

/** The client a screen talks to, as the route table builds it. */
export type OpenCodeClient = ContractApi

/** A prompt attachment, owned by the schema package rather than the contract. */
export type {
  Attachment as PromptAttachment,
  MediaFileAttachment as PromptMediaFileAttachment,
} from "@opencode/schema/prompt"
