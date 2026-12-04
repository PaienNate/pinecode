import type { Rpc } from "@opencode/schema/rpc"
import type { RequestOptions } from "./client.js"
import type { OpenCodeClient } from "../contract/support.js"
import type { RpcCallData, V2Event } from "../contract/types.gen.js"

type RpcEvent = Extract<V2Event, { type: `rpc.${string}` }>

/** A method call the server rejected, which rpc reports as a value rather than a throw. */
type RpcFailure = { readonly type: string; readonly message: string; readonly data?: unknown }

const isRpcFailure = (value: unknown): value is RpcFailure =>
  typeof value === "object" &&
  value !== null &&
  "_tag" in value &&
  (value["_tag"] === "RpcError" || value["_tag"] === "RpcInternalError") &&
  "type" in value &&
  "message" in value

export interface RpcCallOptions extends RequestOptions {
  readonly location?: RpcCallData["query"] extends { location?: infer L } | undefined ? L : never
}

export type RpcArguments<Input, Options> = unknown extends Input
  ? [input: Input, options?: Options]
  : undefined extends Input
    ? [input?: Input, options?: Options]
    : [input: Input, options?: Options]

export type RpcClient<D extends Rpc.PortableDefinition, Options = RpcCallOptions> = {
  readonly [Name in keyof D["methods"]]: (
    ...args: RpcArguments<Rpc.Input<D["methods"][Name]["input"]>, Options>
  ) => Promise<Rpc.Output<D["methods"][Name]["output"]>>
} & {
  readonly events: {
    readonly subscribe: <Name extends keyof D["events"] & string>(
      name: Name,
      options?: Pick<RequestOptions, "signal">,
    ) => AsyncIterable<RpcEventPayload<D, Name>>
    readonly on: <Name extends keyof D["events"] & string>(
      name: Name,
      handler: (event: RpcEventPayload<D, Name>) => Promise<void> | void,
      options?: Pick<RequestOptions, "signal">,
    ) => () => void
  }
}

type RpcEventPayloadFor<
  D extends Rpc.PortableDefinition,
  Name extends keyof D["events"] & string,
> = Omit<RpcEvent, "type" | "data"> & {
  type: `rpc.${D["id"]}.${Name}`
  data: Rpc.EventData<D["events"][Name]["schema"]>
}

export type RpcEventPayload<
  D extends Rpc.PortableDefinition,
  Name extends keyof D["events"] & string = keyof D["events"] & string,
> = { [K in Name]: RpcEventPayloadFor<D, K> }[Name]

export interface RpcApi<Options = RpcCallOptions> {
  <D extends Rpc.PortableDefinition>(definition: D): RpcClient<D, Options>
}

export function makeRpc(
  raw: Pick<OpenCodeClient, "rpc">,
  events: { subscribe(options?: Pick<RequestOptions, "signal">): AsyncIterable<V2Event> },
): RpcApi {
  return (definition) => {
    const subscribe = (
      name: string,
      options?: Pick<RequestOptions, "signal">,
    ): AsyncIterable<RpcEventPayload<Rpc.PortableDefinition>> => {
      if (!Object.hasOwn(definition.events, name)) throw new Error(`Unknown RPC event: ${definition.id}.${name}`)
      const type = eventType(definition, name)
      return {
        [Symbol.asyncIterator]() {
          const controller = new AbortController()
          const signal = options?.signal ? AbortSignal.any([controller.signal, options.signal]) : controller.signal
          const iterator = (async function* () {
            try {
              for await (const published of events.subscribe({ signal })) {
                if (signal.aborted) return
                if (published.type !== type) continue
                // SAFETY: The exact RPC type was selected above; Promise contracts require no client-side transform.
                // oxlint-disable-next-line typescript-eslint/no-unsafe-type-assertion
                yield published as RpcEventPayload<Rpc.PortableDefinition>
              }
            } catch (error) {
              if (!signal.aborted) throw error
            } finally {
              controller.abort()
            }
          })()
          return {
            next: () => iterator.next(),
            return: () => {
              // Interrupt a pending source read before closing the generator.
              controller.abort()
              return iterator.return()
            },
          }
        },
      }
    }
    // SAFETY: Every runtime key comes from this definition's method and event maps, which define RpcClient's mapped keys.
    // oxlint-disable-next-line typescript-eslint/no-unsafe-type-assertion
    return Object.assign(
      Object.fromEntries(
        Object.keys(definition.methods).map((name) => [
          name,
          async (input: unknown, options?: RpcCallOptions) => {
            try {
              // The adapter takes one flat input object rather than the two
              // arguments the generated client wanted.
              const result = await raw.rpc.call({
                rpcID: definition.id,
                method: name,
                // SAFETY: The method schema defines the accepted input; this assertion bridges it to the generic JSON transport.
                // oxlint-disable-next-line typescript-eslint/no-unsafe-type-assertion
                input: input as never,
                location: options?.location,
              })
              return result.output
            } catch (error) {
              if (!isRpcFailure(error)) throw error
              throw error.data === undefined
                ? { type: error.type, message: error.message }
                : { type: error.type, message: error.message, data: error.data }
            }
          },
        ]),
      ),
      {
        events: {
          subscribe,
          on: (
            name: string,
            handler: (event: RpcEventPayload<Rpc.PortableDefinition>) => Promise<void> | void,
            options?: Pick<RequestOptions, "signal">,
          ) => {
            const controller = new AbortController()
            const signal = options?.signal ? AbortSignal.any([controller.signal, options.signal]) : controller.signal
            const source = subscribe(name, { signal })
            void (async () => {
              for await (const event of source) await handler(event)
            })().catch((error: unknown) => console.error(error))
            return () => controller.abort()
          },
        },
      },
    ) as RpcClient<typeof definition>
  }
}

function eventType(definition: Rpc.PortableDefinition, name: string) {
  return `rpc.${definition.id}.${name}` as const
}
