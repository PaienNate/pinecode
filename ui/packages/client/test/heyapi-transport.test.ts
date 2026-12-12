import assert from 'node:assert/strict'
import { test } from 'vitest'
import { createApi } from '../src/heyapi-adapter'
import { isSessionNotFoundError } from '../src/promise/errors'

test('clients retain their own origin, authorization and fetch', async () => {
  const requests: unknown[] = []
  const capture = (name: string) => async (input: RequestInfo | URL, init?: RequestInit) => {
    const r = new Request(input, init)
    requests.push([name, new URL(r.url).host, r.headers.get('authorization')])
    return Response.json({ data: {} })
  }
  const a = createApi({baseUrl:'http://a.invalid', headers:{Authorization:'test-a'}, fetch:capture('a')})
  const b = createApi({baseUrl:'http://b.invalid', fetch:capture('b')})
  await a.session.get({sessionID:'one'})
  await b.session.get({sessionID:'two'})
  assert.deepEqual(requests, [['a','a.invalid','test-a'], ['b','b.invalid',null]])
})

test('a narrowed tagged error exposes the reported resource and message', async () => {
  const api = createApi({ baseUrl:'http://mock.invalid', fetch: async () => Response.json({
    _tag:'SessionNotFoundError', sessionID:'missing', message:'no such session',
  }, {status:404}) })
  await assert.rejects(api.session.get({sessionID:'missing'}), (err: unknown) => {
    assert.ok(isSessionNotFoundError(err))
    assert.equal(err.sessionID, 'missing')
    assert.equal(err.message, 'no such session')
    return true
  })
})

test('no-input operations accept an options-only argument', async () => {
  let aborted = false
  const api = createApi({ baseUrl:'http://mock.invalid', fetch: async (input, init) => {
    aborted = new Request(input, init).signal.aborted
    return Response.json({})
  } })
  await api.server.info({signal:AbortSignal.abort()})
  assert.ok(aborted)
})

test('binary file requests preserve bytes and address the selected file', async () => {
  const bytes = new Uint8Array([0,255,10])
  const api = createApi({baseUrl:'http://files.invalid', fetch:async (input,init) => {
    const r = new Request(input,init)
    const url = new URL(r.url)
    assert.equal(url.searchParams.get('path'),'sub/a b.bin')
    if(r.method==='POST') {
      assert.deepEqual(new Uint8Array(await r.arrayBuffer()), bytes)
      return Response.json({data:{path:'/demo/sub/a b.bin'},location:{directory:'/demo'}})
    }
    return new Response(bytes, {headers:{'Content-Type':'application/octet-stream'}})
  }})
  const input = {path:'sub/a b.bin', location:{directory:'/demo'}}
  await api.experimental.fs.write({...input,payload:new File([bytes],'a b.bin')})
  assert.deepEqual(await api.fs.read(input),bytes)
})

test('operations expose typed queryKey, queryOptions, and mutationOptions', async () => {
  const seenSignals: boolean[] = []
  const api = createApi({
    baseUrl: 'http://query.invalid/',
    fetch: async (input, init) => {
      const r = new Request(input, init)
      seenSignals.push(r.signal.aborted)
      if (r.url.includes('/api/session/ses_1')) {
        return Response.json({ data: { id: 'ses_1', title: 'Demo' } })
      }
      return Response.json({ data: { ok: true } })
    },
  })

  assert.deepEqual(api.server.info.queryKey(), ['http://query.invalid', 'server.info'])
  assert.deepEqual(api.session.get.queryKey(), ['http://query.invalid', 'session.get'])
  assert.deepEqual(api.session.get.queryKey({ sessionID: 'ses_1' }), [
    'http://query.invalid',
    'session.get',
    { sessionID: 'ses_1' },
  ])

  const getOpts = api.session.get.queryOptions({ sessionID: 'ses_1' })
  assert.deepEqual(getOpts.queryKey, ['http://query.invalid', 'session.get', { sessionID: 'ses_1' }])
  const controller = new AbortController()
  const session = await getOpts.queryFn({ signal: controller.signal })
  assert.equal((session as unknown as { id: string }).id, 'ses_1')
  assert.deepEqual(seenSignals, [false])

  const infoOpts = api.server.info.queryOptions()
  await infoOpts.queryFn({ signal: AbortSignal.abort() })
  assert.deepEqual(seenSignals, [false, true])

  const mutOpts = api.session.get.mutationOptions()
  assert.deepEqual(mutOpts.mutationKey, ['http://query.invalid', 'session.get'])
  const mutRes = await mutOpts.mutationFn({ sessionID: 'ses_1' })
  assert.equal((mutRes as unknown as { id: string }).id, 'ses_1')
})
