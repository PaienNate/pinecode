export type CanvasNode = {
  id: string; type: string; x: number; y: number; width: number; height: number
  text?: string; file?: string; url?: string; label?: string
}
export type CanvasEdge = { id: string; fromNode: string; toNode: string; label?: string }
const record = (value: unknown): value is Record<string, unknown> => !!value && typeof value === "object" && !Array.isArray(value)
const text = (value: unknown) => typeof value === "string" ? value.slice(0, 20_000) : undefined
const coord = (value: unknown, min: number, max: number): number | undefined => typeof value === "number" && Number.isFinite(value) && value >= min && value <= max ? value : undefined
export const isCanvasHTML = (path?: string) => !!path && /\.html?$/i.test(path)

export function parseBoard(source: string) {
  const raw: unknown = JSON.parse(source.replace(/^\uFEFF/, ""))
  if (!record(raw)) throw new Error("Invalid JSON Canvas")
  const nodes: CanvasNode[] = []
  const ids = new Set<string>()
  for (const row of Array.isArray(raw.nodes) ? raw.nodes.slice(0, 256) : []) {
    if (!record(row) || typeof row.id !== "string" || !row.id || ids.has(row.id) || typeof row.type !== "string" || !["file", "text", "group", "link"].includes(row.type)) continue
    const x = coord(row.x, -1e6, 1e6), y = coord(row.y, -1e6, 1e6), width = coord(row.width, 1, 8192), height = coord(row.height, 1, 8192)
    if (x === undefined || y === undefined || width === undefined || height === undefined) continue
    ids.add(row.id)
    nodes.push({ id: row.id, type: row.type, x, y, width, height, text: text(row.text), file: text(row.file), url: text(row.url), label: text(row.label) })
  }
  const edges: CanvasEdge[] = []
  for (const row of Array.isArray(raw.edges) ? raw.edges.slice(0, 1024) : []) {
    if (!record(row) || typeof row.id !== "string" || typeof row.fromNode !== "string" || typeof row.toNode !== "string" || !ids.has(row.fromNode) || !ids.has(row.toNode)) continue
    edges.push({ id: row.id, fromNode: row.fromNode, toNode: row.toNode, label: text(row.label) })
  }
  return { nodes, edges }
}
