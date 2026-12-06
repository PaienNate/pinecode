// Frozen compatibility with older external OpenCode servers, not PineCode routes.
import type { Client } from "@hey-api/client-fetch"
import type { Route } from "./heyapi-adapter/routes.gen"
import type * as HeyApi from "./legacy-console-types"

/** What a call site may pass besides the request itself. */
type CallOptions = { headers?: HeadersInit; signal?: AbortSignal };
type Data = { path?: unknown; query?: unknown; body?: unknown };
type Part<T> = [NonNullable<T>] extends [never] ? Record<never, never> : NonNullable<T>;
type WireQuery<T> = { [K in keyof T]: T[K] | (K extends "limit" | "context" ? number : K extends "archived" | "descendants" ? boolean : K extends "parentID" ? null : never) };
type Query<T> = WireQuery<Omit<T, "location[directory]">> & ("location[directory]" extends keyof T ? { location?: { directory?: string } } : Record<never, never>);
type FlatInput<D extends Data> = Part<D["path"]> & Query<Part<D["query"]>> & ([NonNullable<D["body"]>] extends [never] ? Record<never, never> : NonNullable<D["body"]> extends Blob ? { payload: NonNullable<D["body"]> } : Part<D["body"]>);
type Operation<D extends Data, R> = keyof FlatInput<D> extends never
  ? (options?: CallOptions, overrides?: CallOptions) => Promise<R>
  : Record<never, never> extends FlatInput<D> ? (input?: FlatInput<D>, options?: CallOptions) => Promise<R>
  : (input: FlatInput<D>, options?: CallOptions) => Promise<R>;


export const consoleRoutes = {
	"credential.activate": { method: "post", url: "/api/credential/{credentialID}/activate", op: "credentialActivate", path: ["credentialID"], query: [], body: false, unwrap: false },
	"credential.remove": { method: "delete", url: "/api/credential/{credentialID}", op: "credentialRemove", path: ["credentialID"], query: [], body: false, unwrap: false },
	"credential.update": { method: "patch", url: "/api/credential/{credentialID}", op: "credentialUpdate", path: ["credentialID"], query: [], body: true, unwrap: false },
	"experimental.usage.limits": { method: "get", url: "/api/experimental/usage/limits", op: "experimentalUsageLimits", path: [], query: ["location[directory]"], body: false, unwrap: false },
	"integration.command.cancel": { method: "delete", url: "/api/integration/{integrationID}/connect/command/{attemptID}", op: "integrationCommandCancel", path: ["attemptID", "integrationID"], query: ["location[directory]"], body: false, unwrap: false },
	"integration.command.connect": { method: "post", url: "/api/integration/{integrationID}/connect/command", op: "integrationCommandConnect", path: ["integrationID"], query: ["location[directory]"], body: true, unwrap: false },
	"integration.command.status": { method: "get", url: "/api/integration/{integrationID}/connect/command/{attemptID}", op: "integrationCommandStatus", path: ["attemptID", "integrationID"], query: ["location[directory]"], body: false, unwrap: false },
	"integration.connect.external": { method: "post", url: "/api/integration/{integrationID}/connect/external", op: "integrationConnectExternal", path: ["integrationID"], query: ["location[directory]"], body: true, unwrap: false },
	"integration.connect.key": { method: "post", url: "/api/integration/{integrationID}/connect/key", op: "integrationConnectKey", path: ["integrationID"], query: ["location[directory]"], body: true, unwrap: false },
	"integration.get": { method: "get", url: "/api/integration/{integrationID}", op: "integrationGet", path: ["integrationID"], query: ["location[directory]"], body: false, unwrap: false },
	"integration.list": { method: "get", url: "/api/integration", op: "integrationList", path: [], query: ["location[directory]"], body: false, unwrap: false },
	"integration.oauth.cancel": { method: "delete", url: "/api/integration/{integrationID}/connect/oauth/{attemptID}", op: "integrationOauthCancel", path: ["attemptID", "integrationID"], query: ["location[directory]"], body: false, unwrap: false },
	"integration.oauth.complete": { method: "post", url: "/api/integration/{integrationID}/connect/oauth/{attemptID}/complete", op: "integrationOauthComplete", path: ["attemptID", "integrationID"], query: ["location[directory]"], body: true, unwrap: false },
	"integration.oauth.connect": { method: "post", url: "/api/integration/{integrationID}/connect/oauth", op: "integrationOauthConnect", path: ["integrationID"], query: ["location[directory]"], body: true, unwrap: false },
	"integration.oauth.status": { method: "get", url: "/api/integration/{integrationID}/connect/oauth/{attemptID}", op: "integrationOauthStatus", path: ["attemptID", "integrationID"], query: ["location[directory]"], body: false, unwrap: false },
} satisfies Record<string, Route & { method: "get" | "post" | "patch" | "delete"; url: string }>

export type ConsoleApi = {
	credential: {
		activate: Operation<HeyApi.CredentialActivateData, HeyApi.CredentialActivateResponse>;
		remove: Operation<HeyApi.CredentialRemoveData, HeyApi.CredentialRemoveResponse>;
		update: Operation<HeyApi.CredentialUpdateData, HeyApi.CredentialUpdateResponse>;
	};
	integration: {
		command: {
			cancel: Operation<HeyApi.IntegrationCommandCancelData, HeyApi.IntegrationCommandCancelResponse>;
			connect: Operation<HeyApi.IntegrationCommandConnectData, HeyApi.IntegrationCommandConnectResponse>;
			status: Operation<HeyApi.IntegrationCommandStatusData, HeyApi.IntegrationCommandStatusResponse>;
		};
		connect: {
			external: Operation<HeyApi.IntegrationConnectExternalData, HeyApi.IntegrationConnectExternalResponse>;
			key: Operation<HeyApi.IntegrationConnectKeyData, HeyApi.IntegrationConnectKeyResponse>;
		};
		get: Operation<HeyApi.IntegrationGetData, HeyApi.IntegrationGetResponse>;
		list: Operation<HeyApi.IntegrationListData, HeyApi.IntegrationListResponse>;
		oauth: {
			cancel: Operation<HeyApi.IntegrationOauthCancelData, HeyApi.IntegrationOauthCancelResponse>;
			complete: Operation<HeyApi.IntegrationOauthCompleteData, HeyApi.IntegrationOauthCompleteResponse>;
			connect: Operation<HeyApi.IntegrationOauthConnectData, HeyApi.IntegrationOauthConnectResponse>;
			status: Operation<HeyApi.IntegrationOauthStatusData, HeyApi.IntegrationOauthStatusResponse>;
		};
	};
	experimental: {
		usage: {
			limits: Operation<HeyApi.ExperimentalUsageLimitsData, HeyApi.ExperimentalUsageLimitsResponse>;
		};
	};
};

export function invokeConsole(client: Client, route: (typeof consoleRoutes)[keyof typeof consoleRoutes], options: Record<string, unknown>) {
  return client[route.method]({
    ...options, url: route.url,
    ...(route.body ? { headers: { "Content-Type": "application/json", ...Object.fromEntries(new Headers(options.headers as HeadersInit)) } } : {}),
  })
}
