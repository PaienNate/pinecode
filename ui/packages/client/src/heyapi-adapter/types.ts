/** What a call site may pass besides the request itself. */
export type CallOptions = { headers?: HeadersInit; signal?: AbortSignal }

type Data = { path?: unknown; query?: unknown; body?: unknown }
type Part<T> = [NonNullable<T>] extends [never] ? Record<never, never> : NonNullable<T>
type WireQuery<T> = {
  [K in keyof T]:
    | T[K]
    | (K extends "limit" | "context"
        ? number
        : K extends "archived" | "descendants"
          ? boolean
          : K extends "parentID"
            ? null
            : never)
}
type Query<T> = WireQuery<Omit<T, "location[directory]">> &
  ("location[directory]" extends keyof T ? { location?: { directory?: string } } : Record<never, never>)

export type FlatInput<D extends Data> = Part<D["path"]> &
  Query<Part<D["query"]>> &
  ([NonNullable<D["body"]>] extends [never]
    ? Record<never, never>
    : NonNullable<D["body"]> extends Blob
      ? { payload: NonNullable<D["body"]> }
      : Part<D["body"]>)

export type OperationQueryKeyPrefix = readonly [baseUrl: string, route: string]
export type OperationQueryKeyWithInput<I> = readonly [baseUrl: string, route: string, input: I]
export type OperationQueryKey<I = unknown> = OperationQueryKeyPrefix | OperationQueryKeyWithInput<I>

export type OperationQueryOptions<R, K extends readonly unknown[] = OperationQueryKey> = {
  readonly queryKey: K
  readonly queryFn: (context: { signal: AbortSignal }) => Promise<R>
}

export type OperationMutationOptions<I, R> = {
  readonly mutationKey: OperationQueryKeyPrefix
  readonly mutationFn: (input: I) => Promise<R>
}

interface NoInputOperation<R> {
  (options?: CallOptions, overrides?: CallOptions): Promise<R>
  readonly queryKey: () => OperationQueryKeyPrefix
  readonly queryOptions: (options?: CallOptions) => OperationQueryOptions<R, OperationQueryKeyPrefix>
  readonly mutationOptions: (options?: CallOptions) => OperationMutationOptions<void, R>
}

interface OptionalInputOperation<I, R> {
  (input?: I, options?: CallOptions): Promise<R>
  readonly queryKey: (input?: I) => OperationQueryKey<I>
  readonly queryOptions: (input?: I, options?: CallOptions) => OperationQueryOptions<R, OperationQueryKey<I>>
  readonly mutationOptions: (options?: CallOptions) => OperationMutationOptions<I | undefined, R>
}

interface RequiredInputOperation<I, R> {
  (input: I, options?: CallOptions): Promise<R>
  readonly queryKey: (input?: I) => OperationQueryKey<I>
  readonly queryOptions: (input: I, options?: CallOptions) => OperationQueryOptions<R, OperationQueryKeyWithInput<I>>
  readonly mutationOptions: (options?: CallOptions) => OperationMutationOptions<I, R>
}

export type Operation<D extends Data, R> = keyof FlatInput<D> extends never
  ? NoInputOperation<R>
  : Record<never, never> extends FlatInput<D>
    ? OptionalInputOperation<FlatInput<D>, R>
    : RequiredInputOperation<FlatInput<D>, R>
