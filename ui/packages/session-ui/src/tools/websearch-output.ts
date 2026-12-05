export function parseWebSearchOutput(output?: string) {
  if (!output) return
  try {
    const value = JSON.parse(output)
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
