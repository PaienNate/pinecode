package tooling

import "testing"

func TestParsePickReadsBothShapes(t *testing.T) {
	pick, err := ParsePick("jetbrains/list_files")
	if err != nil {
		t.Fatalf("ParsePick: %v", err)
	}
	if pick.Server != "jetbrains" || pick.Tool != "list_files" {
		t.Fatalf("ParsePick = %+v", pick)
	}

	whole, err := ParsePick("memory/*")
	if err != nil {
		t.Fatalf("ParsePick: %v", err)
	}
	if whole.Server != "memory" || whole.Tool != "*" {
		t.Fatalf("ParsePick = %+v", whole)
	}
}

func TestParsePickRefusesAmbiguousEntries(t *testing.T) {
	for _, value := range []string{"", "  ", "jetbrains", "jetbrains/", "/list_files", "a/b/c", "jetbrains/ /x"} {
		if _, err := ParsePick(value); err == nil {
			t.Errorf("ParsePick(%q) accepted an entry it cannot match", value)
		}
	}
}

func TestMatchesComparesThePair(t *testing.T) {
	pick := Pick{Server: "demo", Tool: "tool"}
	if !pick.Matches("demo", "tool") {
		t.Fatal("a pick did not match the pair it names")
	}
	// demo_x/tool 合成后只差一个下划线，按合成名判断会互相骗过。
	if pick.Matches("demo_x", "tool") {
		t.Fatal("a pick matched a server it does not name")
	}
}

func TestMatchesTreatsStarAsTheWholeServer(t *testing.T) {
	pick := Pick{Server: "memory", Tool: "*"}
	if !pick.Matches("memory", "recall") || !pick.Matches("memory", "store") {
		t.Fatal("a whole-server pick missed one of its tools")
	}
	if pick.Matches("other", "recall") {
		t.Fatal("a whole-server pick leaked to another server")
	}
}
