package mcp

import "testing"

func TestPickToolsMatchesOnThePairNotOnTheName(t *testing.T) {
	infos := []ToolInfo{
		{Server: "demo", Name: "tool"},
		{Server: "demo_x", Name: "tool"},
		{Server: "demo", Name: "other"},
	}

	// "demo/tool" must not admit "demo_x/tool": composed, the two names differ
	// only by an underscore, and a prefix check on the composed name would pass
	// both.
	got := pickTools(infos, []Pick{{Server: "demo", Tool: "tool"}})
	if len(got) != 1 || got[0].Server != "demo" || got[0].Name != "tool" {
		t.Fatalf("a single-tool pick admitted %+v", got)
	}

	// A whole-server pick takes that server only.
	got = pickTools(infos, []Pick{{Server: "demo", Tool: "*"}})
	if len(got) != 2 {
		t.Fatalf("a server pick admitted %+v", got)
	}
	for _, info := range got {
		if info.Server != "demo" {
			t.Fatalf("a server pick leaked %+v", info)
		}
	}
}

func TestPickToolsWithNoPicksOffersNothing(t *testing.T) {
	infos := []ToolInfo{{Server: "demo", Name: "tool"}}

	if got := pickTools(infos, nil); got != nil {
		t.Fatalf("no picks offered %+v", got)
	}
	if got := pickTools(infos, []Pick{}); got != nil {
		t.Fatalf("an empty pick list offered %+v", got)
	}
}

// 声明里的名字可能被判成超长而带哈希尾巴，白名单匹配发生在合成之前，所以
// 长短都不影响命中。
func TestPickToolsMatchesBeforeComposition(t *testing.T) {
	long := ToolInfo{Server: "a-very-long-server-name-that-will-be-shortened", Name: "and-a-long-tool-name-too"}

	got := pickTools([]ToolInfo{long}, []Pick{{Server: long.Server, Tool: long.Name}})
	if len(got) != 1 {
		t.Fatalf("a long declaration was not matched by its pair: %+v", got)
	}
}
