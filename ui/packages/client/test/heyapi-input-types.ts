import type { ContractApi } from '../src/heyapi-adapter'

declare const api: ContractApi
void api.session.get({sessionID:'s'})
void api.agent.list({location:{directory:'/demo'}})
void api.server.info({signal:AbortSignal.abort()})
// @ts-expect-error a session lookup cannot omit the path
void api.session.get()
// @ts-expect-error reject misspelled path keys
void api.session.get({sessionId:'s'})
// @ts-expect-error POST fields are checked too
void api.session.prompt({sessionID:'s',text:42})
