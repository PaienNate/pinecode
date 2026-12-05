import { describe, expect, test } from "bun:test"
import type { TeamInfo } from "@opencode/client/promise"
import {
  addMember,
  buildSaveTeam,
  formatPick,
  hasPick,
  hasServer,
  invertSelection,
  invertServers,
  joinList,
  parsePick,
  parsePicks,
  removeMember,
  removePick,
  selectAll,
  selectAllServers,
  serverSelection,
  splitList,
  togglePick,
  toggleServer,
} from "./machine"

describe("settings teams machine", () => {
  test("reads the one canonical entry shape and refuses anything else", () => {
    expect(parsePick("jetbrains/list_files")).toEqual({ server: "jetbrains", tool: "list_files" })
    expect(parsePick("memory/*")).toEqual({ server: "memory", tool: "*" })
    expect(parsePick(" jetbrains / list_files ")).toEqual({ server: "jetbrains", tool: "list_files" })

    // 服务端也拒绝这些，页面不能产出它们。
    for (const entry of ["", "  ", "jetbrains", "jetbrains/", "/list_files", "a/b/c"]) {
      expect(parsePick(entry)).toBeUndefined()
    }
  })

  test("drops the entries that do not parse instead of failing the whole list", () => {
    expect(parsePicks(["memory/*", "broken", "jetbrains/list_files"]).map(formatPick)).toEqual([
      "memory/*",
      "jetbrains/list_files",
    ])
  })

  test("a whole-server grant answers for every tool of that server", () => {
    const entries = ["memory/*"]
    expect(hasPick(entries, "memory", "recall")).toBe(true)
    expect(hasServer(entries, "memory")).toBe(true)
    expect(hasPick(entries, "other", "recall")).toBe(false)
  })

  test("ticking one tool replaces a whole-server grant for that server", () => {
    const entries = togglePick(["memory/*"], { server: "memory", tool: "recall" })
    // 整台授权已经覆盖了它，留着两行会让人以为只勾了一个工具。
    expect(entries).toEqual(["memory/recall"])
  })

  test("ticking the same tool again removes it", () => {
    expect(togglePick(["memory/recall"], { server: "memory", tool: "recall" })).toEqual([])
  })

  test("a whole-server grant drops the per-tool entries of that server", () => {
    const entries = toggleServer(["memory/recall", "memory/store", "jetbrains/list_files"], "memory")
    expect(entries).toEqual(["jetbrains/list_files", "memory/*"])
  })

  test("unticking the whole server removes every entry of it", () => {
    expect(toggleServer(["memory/*", "jetbrains/list_files"], "memory")).toEqual(["jetbrains/list_files"])
  })

  test("reads and writes the comma-separated skill field", () => {
    expect(splitList(" rpa-feat , , crossreview ")).toEqual(["rpa-feat", "crossreview"])
    expect(joinList(["rpa-feat", "crossreview"])).toBe("rpa-feat, crossreview")
    expect(splitList(joinList(["a", "b"]))).toEqual(["a", "b"])
  })

  test("the save body carries only the configured half", () => {
    const draft: TeamInfo = {
      name: "feature-crew",
      leadership: {
        // 服务端算出来的字段必须在保存时消失：它们不是配置。
        members: [{ model: "zc/claude-opus-5.5", net_tokens: 989031, context_window: 200000, price_input: 15 }],
        scope: { skills: ["rpa-feat"], mcp: ["jetbrains/list_files"] },
      },
      staff: {
        members: [{ model: " local/qwen3-flash ", net_tokens: 988277, context_window_override: 32768 }],
        scope: { skills: [], mcp: ["memory/*"] },
      },
    }

    expect(buildSaveTeam(draft, "  feature-crew  ")).toEqual({
      name: "feature-crew",
      leadership: {
        members: [{ model: "zc/claude-opus-5.5" }],
        scope: { skills: ["rpa-feat"], mcp: ["jetbrains/list_files"] },
      },
      staff: {
        members: [{ model: "local/qwen3-flash", context_window_override: 32768 }],
        scope: { skills: [], mcp: ["memory/*"] },
      },
    })
  })

  test("a blank member row never reaches the server", () => {
    const draft: TeamInfo = {
      name: "empty",
      leadership: { members: [{ model: "  ", net_tokens: 0 }], scope: { skills: [], mcp: [] } },
      staff: { members: [], scope: { skills: [], mcp: [] } },
    }

    const body = buildSaveTeam(draft, "empty")
    expect(body.leadership.members).toEqual([])
    expect(body.staff.members).toEqual([])
  })

  test("adding a picked model appends it, and refuses a duplicate", () => {
    const once = addMember([], "local/qwen3-flash")
    expect(once).toEqual([{ model: "local/qwen3-flash", net_tokens: 0 }])

    // 弹窗里连点两次同一个模型很常见：名册里不能出现两个同名成员。
    expect(addMember(once, " local/qwen3-flash ")).toEqual(once)
    expect(addMember(once, "")).toEqual(once)
    expect(addMember(once, "deepseek/deepseek-flash")).toEqual([
      { model: "local/qwen3-flash", net_tokens: 0 },
      { model: "deepseek/deepseek-flash", net_tokens: 0 },
    ])
  })

  test("removing a seat drops exactly that one", () => {
    const members = [{ model: "a/1" }, { model: "b/2" }, { model: "c/3" }]
    expect(removeMember(members, 1).map((member) => member.model)).toEqual(["a/1", "c/3"])
  })

  test("a server's checkbox has three states, not two", () => {
    // 设计指南 7.2.9：父级分支应反映子级的选择状态，收起时也要能判断。
    const tools = ["list_files", "get_symbol", "rename"]

    expect(serverSelection([], "jetbrains", tools)).toBe("none")
    expect(serverSelection(["jetbrains/list_files"], "jetbrains", tools)).toBe("partial")
    expect(serverSelection(["jetbrains/list_files", "jetbrains/get_symbol"], "jetbrains", tools)).toBe("partial")
    expect(serverSelection(["jetbrains/*"], "jetbrains", tools)).toBe("all")
    expect(
      serverSelection(["jetbrains/list_files", "jetbrains/get_symbol", "jetbrains/rename"], "jetbrains", tools),
    ).toBe("all")
    // 没连上的服务器没有工具可勾，父级只能是未选。
    expect(serverSelection(["jetbrains/list_files"], "jetbrains", [])).toBe("none")
  })

  test("a picked MCP entry can be removed on its own", () => {
    // 设计指南 7.2.3：级联选择应提供已选内容的便捷删除操作。
    expect(removePick(["memory/*", "jetbrains/list_files"], "memory/*")).toEqual(["jetbrains/list_files"])
    expect(removePick(["memory/*", "jetbrains/list_files"], "not-there")).toEqual(["memory/*", "jetbrains/list_files"])
    expect(removePick([" memory/* "], "memory/*")).toEqual([])
  })

  test("全选 and 反选 for a flat list", () => {
    const options = ["caveman", "rpa-feat", "vue-best-practices"]

    expect(selectAll(options)).toEqual(options)
    expect(invertSelection([], options)).toEqual(options)
    expect(invertSelection(["rpa-feat"], options)).toEqual(["caveman", "vue-best-practices"])
    // 全选之后反选是空，反选两次回到原样。
    expect(invertSelection(selectAll(options), options)).toEqual([])
    expect(invertSelection(invertSelection(["rpa-feat"], options), options)).toEqual(["rpa-feat"])
  })

  test("全选 and 反选 for the MCP tree at server level", () => {
    expect(selectAllServers(["goland", "memory"])).toEqual(["goland/*", "memory/*"])

    // 反选：眼见的"已选或部分选中"都算选中，所以整台与单工具授权一起被清掉；
    // 一个没选的服务器则拿到整台授权。
    expect(invertServers([], ["goland", "memory"])).toEqual(["goland/*", "memory/*"])
    expect(invertServers(["goland/*"], ["goland", "memory"])).toEqual(["memory/*"])
    expect(invertServers(["goland/list_files"], ["goland", "memory"])).toEqual(["memory/*"])
    // 不在列表里的服务器原样保留。
    expect(invertServers(["gone/tool"], ["goland"])).toEqual(["gone/tool", "goland/*"])
  })
})
