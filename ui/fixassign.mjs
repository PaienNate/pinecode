// Codemod for solid/reactivity's `shouldAssign`: a createMemo/createSelector/
// mergeProps call whose result is not captured in a variable. Hoist it to a
// `const` before the enclosing statement and keep the property as a shorthand.
import fs from "node:fs"
import ts from "typescript"

const report = JSON.parse(fs.readFileSync(process.argv[2], "utf8"))
const only = process.argv[3]

const MSG = "For proper analysis, a variable should be used to capture"

function makeOffsetOf(text) {
  const lineStarts = [0]
  for (let i = 0; i < text.length; i++) if (text[i] === "\n") lineStarts.push(i + 1)
  return (line, column) => Math.min((lineStarts[line - 1] ?? text.length) + column - 1, text.length)
}

function nodeAtRange(sf, start, end, pred) {
  let best = null
  const visit = (node) => {
    if (node.getStart(sf) === start && node.getEnd() === end && pred(node)) best = node
    ts.forEachChild(node, visit)
  }
  visit(sf)
  return best
}

const byFile = new Map()
for (const f of report) {
  if (only && !f.filePath.includes(only)) continue
  const hits = f.messages.filter((m) => m.ruleId === "solid/reactivity" && m.message.startsWith(MSG))
  if (hits.length) byFile.set(f.filePath, hits)
}

let files = 0
let edits = 0
const skipped = []

for (const [file, messages] of byFile) {
  const text = fs.readFileSync(file, "utf8")
  const sf = ts.createSourceFile(file, text, ts.ScriptTarget.Latest, true, ts.ScriptKind.TSX)
  const offsetOf = makeOffsetOf(text)
  const changes = []

  for (const m of messages) {
    const start = offsetOf(m.line, m.column)
    const end = offsetOf(m.endLine, m.endColumn)
    const call = nodeAtRange(sf, start, end, ts.isCallExpression)
    if (!call) {
      skipped.push(`${file}:${m.line} no call`)
      continue
    }
    // the property whose value is exactly this call
    let prop = call.parent
    while (prop && !ts.isPropertyAssignment(prop)) prop = prop.parent
    if (!prop || prop.initializer !== call || !ts.isIdentifier(prop.name)) {
      skipped.push(`${file}:${m.line} shape`)
      continue
    }
    // the statement the object literal lives in
    let stmt = prop
    while (stmt && !ts.isStatement(stmt)) stmt = stmt.parent
    if (!stmt) {
      skipped.push(`${file}:${m.line} no statement`)
      continue
    }
    const name = prop.name.text
    const callText = text.slice(call.getStart(sf), call.getEnd())
    const stmtStart = stmt.getStart(sf)
    // a statement can only be inserted where a statement belongs
    if (!stmt.parent || !(ts.isBlock(stmt.parent) || ts.isSourceFile(stmt.parent) || ts.isCaseClause(stmt.parent))) {
      skipped.push(`${file}:${m.line} parent ${stmt.parent && ts.SyntaxKind[stmt.parent.kind]}`)
      continue
    }
    // insert at the start of the line so the original indentation stays on `stmt`
    const lineStart = text.lastIndexOf("\n", stmtStart) + 1
    const indent = text.slice(lineStart, stmtStart)
    // one edit list, applied back to front, so no offset goes stale
    changes.push({ start: prop.getStart(sf), end: prop.getEnd(), text: name })
    changes.push({ start: lineStart, end: lineStart, text: `${indent}const ${name} = ${callText}\n\n` })
  }

  if (!changes.length) continue

  changes.sort((a, b) => b.start - a.start || b.end - a.end)
  let out = text
  for (const c of changes) out = out.slice(0, c.start) + c.text + out.slice(c.end)

  fs.writeFileSync(file, out)
  files++
  edits += changes.length
}

console.log(`files changed: ${files}, edits: ${edits}`)
if (skipped.length) {
  console.log(`skipped: ${skipped.length}`)
  console.log(skipped.slice(0, 12).join("\n"))
}
