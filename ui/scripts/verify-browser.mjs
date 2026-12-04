// Loads the extracted UI in a real browser against the live backend and reports what happened.
import { chromium } from "/home/pinenut/GolandProjects/opencode-webui/node_modules/.pnpm/playwright@1.60.0/node_modules/playwright/index.mjs"

const URL_TARGET = process.argv[2] ?? "http://127.0.0.1:3001"
const SHOT = process.argv[3] ?? "/tmp/ui.png"

const browser = await chromium.launch({
  executablePath:
    process.env.CHROME_BIN ??
    "/home/pinenut/.cache/ms-playwright/chromium_headless_shell-1228/chrome-headless-shell-linux64/chrome-headless-shell",
  args: ["--no-sandbox"],
})
const page = await browser.newPage({ viewport: { width: 1440, height: 900 } })

const console_errors = []
const page_errors = []
const failed_requests = []
const api_calls = []

page.on("console", (m) => {
  if (m.type() === "error") console_errors.push(m.text().slice(0, 300))
})
page.on("pageerror", (e) => page_errors.push(String(e.message).slice(0, 300)))
page.on("requestfailed", (r) => failed_requests.push(`${r.method()} ${r.url()} :: ${r.failure()?.errorText}`))
page.on("response", async (r) => {
  const u = new URL(r.url())
  if (u.pathname.startsWith("/api/") && u.pathname !== "/api/event") api_calls.push(`${r.status()} ${u.pathname}`)
})

await page.goto(URL_TARGET, { waitUntil: "domcontentloaded", timeout: 30000 })
// give Solid time to mount, then let the first round of queries settle
await page.waitForTimeout(9000)

const title = await page.title()
const bodyText = (await page.locator("body").innerText().catch(() => "")).replace(/\s+/g, " ").slice(0, 600)
const rootChildren = await page.evaluate(() => document.getElementById("root")?.children.length ?? -1)
const htmlLen = (await page.content()).length

await page.screenshot({ path: SHOT, fullPage: false })

console.log("=== 标题 ===")
console.log(title)
console.log("\n=== #root 子节点数 ===")
console.log(rootChildren)
console.log("\n=== DOM 长度 ===")
console.log(htmlLen)
console.log("\n=== 页面可见文本(前 600) ===")
console.log(bodyText || "(空)")
console.log("\n=== API 调用 ===")
console.log(api_calls.length ? [...new Set(api_calls)].join("\n") : "(无)")
console.log("\n=== 请求失败 ===")
console.log(failed_requests.length ? failed_requests.slice(0, 15).join("\n") : "(无)")
console.log("\n=== console 错误 ===")
console.log(console_errors.length ? console_errors.slice(0, 15).join("\n---\n") : "(无)")
console.log("\n=== 未捕获异常 ===")
console.log(page_errors.length ? page_errors.slice(0, 15).join("\n---\n") : "(无)")
console.log("\n截图:", SHOT)

await browser.close()
