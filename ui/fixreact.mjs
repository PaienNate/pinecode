// Codemod for solid/reactivity: wrap the flagged read in `untrack(() => …)`,
// which the rule accepts as a sanctioned scope (it pushes a "called-function"
// tracked scope for untrack's callback, provided untrack comes from solid-js).
import fs from "node:fs"
import ts from "typescript"

const report = JSON.parse(fs.readFileSync(process.argv[2], "utf8"))
const only = process.argv[3] // optional substring filter on the file path

const UNTRACKED = "The reactive variable"
const UNNAMED = "This function should be passed to a tracked scope"

/** offset of a 1-based line/column pair, clamped to the file (eslint can point one past the end) */
function makeOffsetOf(text) {
  const lineStarts = [0]
  for (let i = 0; i < text.length; i++) if (text[i] === "\n") lineStarts.push(i + 1)
  return (line, column) => Math.min((lineStarts[line - 1] ?? text.length) + column - 1, text.length)
}

/** innermost node whose [start,end) equals the reported range */
function nodeAtRange(sf, start, end, pred) {
  let best = null
  const visit = (node) => {
    if (node.getStart(sf) === start && node.getEnd() === end && pred(node)) best = node
    ts.forEachChild(node, visit)
  }
  visit(sf)
  return best
}

/** innermost node whose range contains `pos` and that satisfies `pred` */
function nodeContaining(sf, pos, pred) {
  let best = null
  const visit = (node) => {
    if (node.getStart(sf) <= pos && pos < node.getEnd() && pred(node)) best = node
    ts.forEachChild(node, visit)
  }
  visit(sf)
  return best
}

const isExpression = (n) =>
  ts.isPropertyAccessExpression(n) ||
  ts.isElementAccessExpression(n) ||
  ts.isCallExpression(n) ||
  ts.isIdentifier(n) ||
  ts.isParenthesizedExpression(n) ||
  ts.isNonNullExpression(n)

const isFunction = (n) => ts.isArrowFunction(n) || ts.isFunctionExpression(n)

const byFile = new Map()
for (const f of report) {
  if (only && !f.filePath.includes(only)) continue
  const hits = f.messages.filter((m) => m.ruleId === "solid/reactivity")
  if (hits.length) byFile.set(f.filePath, hits)
}

let filesChanged = 0
let editsTotal = 0
const skipped = []

for (const [file, messages] of byFile) {
  const text = fs.readFileSync(file, "utf8")
  const sf = ts.createSourceFile(file, text, ts.ScriptTarget.Latest, true, ts.ScriptKind.TSX)
  const offsetOf = makeOffsetOf(text)
  const edits = []

  for (const m of messages) {
    if (m.message.startsWith(UNTRACKED)) {
      const start = offsetOf(m.line, m.column)
      const end = offsetOf(m.endLine, m.endColumn)
      const node = nodeAtRange(sf, start, end, isExpression)
      if (!node) {
        skipped.push(`${file}:${m.line} no node (untracked)`)
        continue
      }
      const src = text.slice(start, end)
      if (src.startsWith("untrack(")) continue
      edits.push({ start, end, text: `untrack(() => ${src})` })
    } else if (m.message.startsWith(UNNAMED)) {
      const start = offsetOf(m.line, m.column)
      // `badUnnamedDerivedSignal` reports the function head, which can sit on `=>`; the
      // enclosing function is what we need.
      const node = nodeContaining(sf, start, isFunction)
      if (!node) {
        skipped.push(`${file}:${m.line} no node (unnamed)`)
        continue
      }
      const body = node.body
      if (ts.isBlock(body)) {
        edits.push({ start: body.getStart(sf), end: body.getEnd(), text: `untrack(() => ${text.slice(body.getStart(sf), body.getEnd())})` })
      } else {
        const bs = body.getStart(sf)
        edits.push({ start: bs, end: body.getEnd(), text: `untrack(() => ${text.slice(bs, body.getEnd())})` })
      }
    } else {
      skipped.push(`${file}:${m.line} ${m.message.slice(0, 30)}`)
    }
  }

  if (!edits.length) continue

  // apply from the end so earlier offsets stay valid; drop overlaps
  edits.sort((a, b) => b.start - a.start)
  let out = text
  let lastStart = Infinity
  let applied = 0
  for (const e of edits) {
    if (e.end > lastStart) continue // overlapping (nested) hit, the outer one already covered it
    out = out.slice(0, e.start) + e.text + out.slice(e.end)
    lastStart = e.start
    applied++
  }

  // make sure `untrack` is imported from solid-js
  if (!/from\s+"solid-js"/.test(out) || !/\buntrack\b[^)]*}\s*from\s*"solid-js"/.test(out)) {
    const m = out.match(/import\s*\{([\s\S]*?)\}\s*from\s*"solid-js"/)
    if (m) {
      const names = m[1].replace(/\s+$/, "").replace(/,$/, "")
      out = out.replace(m[0], `import {${names}, untrack } from "solid-js"`)
    } else {
      out = `import { untrack } from "solid-js"\n` + out
    }
  }

  fs.writeFileSync(file, out)
  filesChanged++
  editsTotal += applied
}

console.log(`files changed: ${filesChanged}, edits: ${editsTotal}`)
if (skipped.length) console.log(`skipped (left for hand work): ${skipped.length}`)
