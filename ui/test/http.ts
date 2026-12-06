import { once } from "node:events"
import { createServer } from "node:http"
import { Readable } from "node:stream"

export async function serveHTTP(handle: (request: Request) => Response | Promise<Response>) {
  const server = createServer((incoming, outgoing) => {
    const method = incoming.method ?? "GET"
    const request = new Request(new URL(incoming.url ?? "/", url), {
      method,
      headers: new Headers(Array.from({ length: incoming.rawHeaders.length / 2 }, (_, i) =>
        [incoming.rawHeaders[2 * i], incoming.rawHeaders[2 * i + 1]])),
      ...(method === "GET" || method === "HEAD"
        ? {}
        : { body: Readable.toWeb(incoming) as ReadableStream, duplex: "half" }),
    })
    void Promise.resolve().then(() => handle(request)).then(async (response) => {
      outgoing.writeHead(response.status, Object.fromEntries(response.headers))
      outgoing.end(Buffer.from(await response.arrayBuffer()))
    }).catch((error: unknown) => outgoing.destroy(error instanceof Error ? error : new Error(String(error))))
  })
  server.listen(0, "127.0.0.1")
  await once(server, "listening")
  const address = server.address()
  if (!address || typeof address === "string") throw new Error("Expected a TCP address")
  const url = new URL(`http://127.0.0.1:${address.port}`)
  return {
    url,
    async close() {
      const closed = new Promise<void>((resolve, reject) => server.close((error) => error ? reject(error) : resolve()))
      server.closeAllConnections()
      await closed
    },
  }
}
