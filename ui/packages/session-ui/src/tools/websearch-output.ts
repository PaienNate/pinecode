export function parseWebSearchOutput(output?: string) {
  if (!output) return
  try {
    // The tool output crosses the wire as JSON; every field is checked below.
    const value = JSON.parse(output) as {
      results?: Array<{ url?: unknown }>
      engines?: Array<{ engine?: unknown; status?: unknown; results?: unknown }>
    } | null
    if (!Array.isArray(value?.results) || !Array.isArray(value?.engines)) return
    const urls: string[] = []
    for (const row of value.results) {
      if (typeof row?.url !== "string") continue
      try {
        const url = new URL(row.url)
        if ((url.protocol === "http:" || url.protocol === "https:") && !url.username && !url.password)
          urls.push(row.url)
      } catch {
        // A single invalid result should not hide the remaining links.
      }
    }
    const reports: { engine: string; status: string; results: number }[] = []
    for (const report of value.engines) {
      if (typeof report?.engine !== "string" || typeof report.status !== "string" || typeof report.results !== "number") continue
      reports.push({ engine: report.engine, status: report.status, results: report.results })
    }
    return { urls: [...new Set(urls)], reports }
  } catch {
    return undefined
  }
}
