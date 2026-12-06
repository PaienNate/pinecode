// fetch cannot report upload progress and Chromium only streams request bodies over HTTP/2, so
// the one request that needs both goes through XMLHttpRequest. The browser streams the File
// from disk; nothing is buffered in the renderer.
export function progressFetch(report: (loaded: number) => void): typeof globalThis.fetch {
  const send = async (input: RequestInfo | URL, init?: RequestInit) => {
    const request = new Request(input, init)
    const body = await request.blob()
    return new Promise<Response>((resolve, reject) => {
      const signal = request.signal

      if (signal?.aborted) return reject(new DOMException("Upload aborted", "AbortError"))

      const xhr = new XMLHttpRequest()
      xhr.open(request.method, request.url)

      request.headers.forEach((value, name) => xhr.setRequestHeader(name, value))
      xhr.upload.addEventListener("progress", (event) => report(event.loaded))
      xhr.addEventListener("load", () => {
        const type = xhr.getResponseHeader("content-type")
        const empty = [204, 205, 304].includes(xhr.status)
        resolve(
          new Response(empty ? null : xhr.responseText, {
            status: xhr.status,
            headers: type ? { "content-type": type } : undefined,
          }),
        )
      })
      xhr.addEventListener("error", () => reject(new TypeError("Upload failed")))
      xhr.addEventListener("abort", () => reject(new DOMException("Upload aborted", "AbortError")))
      signal?.addEventListener("abort", () => xhr.abort(), { once: true })
      // SAFETY: Upload callers pass a File as the request body.
      xhr.send(body)
    })
  }

  // Bun's fetch type carries preconnect; the browser never calls it.
  return Object.assign(send, { preconnect: () => {} })
}
