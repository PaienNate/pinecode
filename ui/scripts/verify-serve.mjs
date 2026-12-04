// Serves the extracted web UI and proxies API/auth traffic to the real backend,
// injecting the Basic credential so the UI never has to ask for the password.
//
// Used only to verify the extracted dist against a live server.
import { createReadStream, existsSync, statSync } from "node:fs"
import { createServer, request as httpRequest } from "node:http"
import { request as httpsRequest } from "node:https"
import path from "node:path"

const DIST = process.argv[2]
const BACKEND = new URL(process.argv[3])
const USER = process.argv[4] ?? "opencode"
const PASSWORD = process.argv[5] ?? ""
const PORT = Number(process.argv[6] ?? 3001)

const auth = "Basic " + Buffer.from(`${USER}:${PASSWORD}`).toString("base64")
const isApi = (p) => p === "/api" || p.startsWith("/api/") || p.startsWith("/auth/") || p === "/openapi.json"

const MIME = {
  ".html": "text/html; charset=utf-8",
  ".js": "text/javascript; charset=utf-8",
  ".mjs": "text/javascript; charset=utf-8",
  ".css": "text/css; charset=utf-8",
  ".json": "application/json; charset=utf-8",
  ".webmanifest": "application/manifest+json",
  ".svg": "image/svg+xml",
  ".png": "image/png",
  ".ico": "image/x-icon",
  ".jpg": "image/jpeg",
  ".woff2": "font/woff2",
  ".woff": "font/woff",
  ".ttf": "font/ttf",
  ".wasm": "application/wasm",
  ".map": "application/json; charset=utf-8",
  ".txt": "text/plain; charset=utf-8",
}

function proxy(req, res) {
  const doRequest = BACKEND.protocol === "https:" ? httpsRequest : httpRequest
  const upstream = doRequest(
    {
      protocol: BACKEND.protocol,
      hostname: BACKEND.hostname,
      port: BACKEND.port,
      method: req.method,
      path: req.url,
      headers: {
        ...req.headers,
        host: BACKEND.host,
        authorization: auth,
        // never forward the client's own (absent) credential
      },
    },
    (up) => {
      res.writeHead(up.statusCode ?? 502, up.headers)
      up.pipe(res)
    },
  )
  upstream.on("error", (error) => {
    console.error("[proxy]", error.message)
    if (!res.headersSent) res.writeHead(502)
    res.end("upstream error")
  })
  req.pipe(upstream)
}

function serveStatic(req, res, pathname) {
  const key = decodeURIComponent(pathname).replace(/^\//, "")
  const candidate = path.join(DIST, key)
  const inside = candidate === DIST || candidate.startsWith(DIST + path.sep)
  const file = inside && key && existsSync(candidate) && statSync(candidate).isFile() ? candidate : null
  // SPA fallback: unknown paths get index.html, exactly like the CLI's web-ui handler.
  const target = file ?? path.join(DIST, "index.html")
  if (!existsSync(target)) {
    res.writeHead(404).end("dist missing")
    return
  }
  const html = target.endsWith("index.html")
  res.writeHead(200, {
    "content-type": MIME[path.extname(target)] ?? "application/octet-stream",
    "cache-control": html ? "no-cache" : "public, max-age=31536000, immutable",
    "x-content-type-options": "nosniff",
  })
  if (req.method === "HEAD") return res.end()
  createReadStream(target).pipe(res)
}

createServer((req, res) => {
  const pathname = new URL(req.url, "http://localhost").pathname
  if (isApi(pathname)) return proxy(req, res)
  serveStatic(req, res, pathname)
}).listen(PORT, "0.0.0.0", () => {
  console.log(`serving ${DIST}`)
  console.log(`proxy    ${BACKEND.origin} -> ${pathnameSafe()}`)
  console.log(`listening http://127.0.0.1:${PORT}`)
})

function pathnameSafe() {
  return `${BACKEND.origin}/api/*`
}
