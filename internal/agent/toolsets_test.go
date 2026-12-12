package agent

import "testing"

// 两条工具面是这套设计的身份约束：改它必须改代码、必须过这里的断言。
// 因此这里不写"大致包含"，而是逐项、按顺序比对。

func TestLeaderToolFaceIsTheLockedList(t *testing.T) {
	want := []string{"read", "glob", "grep", "list", "skill", "webfetch", "websearch", "todowrite", "question", "propose", "shell", "job", "subagent", "canvas_inspect"}

	got := LeaderTools()
	if len(got) != len(want) {
		t.Fatalf("leader tool face has %d tools, want %d: %v", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("leader tool face[%d] = %q, want %q (full: %v)", i, got[i], want[i], got)
		}
	}
}

func TestLeaderToolFaceHasNoDirectWriteTool(t *testing.T) {
	// 一把手没有直接写文件的工具。shell 留在面里是有意的（见 LeaderTools 的注释），
	// 但这八个一个都不能出现：它们让"领导不动手"这条约束变成一句建议。
	forbidden := []string{"write", "edit", "apply_patch", "mkdir", "mv", "rm", "rmdir", "touch", "canvas_show"}

	face := make(map[string]bool)
	for _, name := range LeaderTools() {
		face[name] = true
	}
	for _, name := range forbidden {
		if face[name] {
			t.Errorf("the leader tool face carries the write tool %q", name)
		}
	}
}

func TestStaffToolFaceHasNoDelegationOrHumanChannel(t *testing.T) {
	// 成员不能派活（防递归：一个人只能被派一次活），也不能问人
	// （它无人值守，问了没人答，只会卡死父回合）。
	face := make(map[string]bool)
	for _, name := range StaffTools() {
		face[name] = true
	}
	for _, name := range []string{"subagent", "question", "todowrite"} {
		if face[name] {
			t.Errorf("the staff tool face carries %q", name)
		}
	}

	// 成员要能干活：读写跑三样都在。
	for _, name := range []string{"read", "grep", "write", "edit", "apply_patch", "shell", "job", "canvas_show", "canvas_inspect"} {
		if !face[name] {
			t.Errorf("the staff tool face is missing %q", name)
		}
	}
}

func TestToolFacesAreCopies(t *testing.T) {
	got := LeaderTools()
	got[0] = "tampered"

	if LeaderTools()[0] == "tampered" {
		t.Fatal("LeaderTools handed out the backing array; one caller can rewrite the face")
	}
}
