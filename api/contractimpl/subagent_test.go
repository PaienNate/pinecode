package contractimpl

import "testing"

// 成员被要求按五字段交活，但格式是提示词约定的，不是协议强制的：
// 解析要能兜住"它照做了"和"它写了散文"两种。
func TestParseReportReadsTheFiveFields(t *testing.T) {
	text := "status: ok\n" +
		"did: 抽出了 cookie 读写函数\n" +
		"files: internal/webauth/cookie.go, internal/webauth/login.go\n" +
		"checks: go build ./... (exit 0); go test ./internal/webauth (exit 1)\n" +
		"transcript: 不重要，父回合负责填\n"

	result := parseReport(text)

	if result.Status != "ok" {
		t.Errorf("status = %q", result.Status)
	}
	if result.Did != "抽出了 cookie 读写函数" {
		t.Errorf("did = %q", result.Did)
	}
	if len(result.Files) != 2 || result.Files[0] != "internal/webauth/cookie.go" {
		t.Errorf("files = %v", result.Files)
	}
	if len(result.Checks) != 2 {
		t.Fatalf("checks = %+v", result.Checks)
	}
	if result.Checks[0].Cmd != "go build ./..." || result.Checks[0].Exit != 0 {
		t.Errorf("first check = %+v", result.Checks[0])
	}
	if result.Checks[1].Cmd != "go test ./internal/webauth" || result.Checks[1].Exit != 1 {
		t.Errorf("second check = %+v", result.Checks[1])
	}
}

func TestParseReportFallsBackToProse(t *testing.T) {
	result := parseReport("我把 cookie 改成 httpOnly 了，构建通过。\n顺手删了一个没用的常量。")

	if result.Status != "ok" {
		t.Errorf("status = %q", result.Status)
	}
	if result.Did != "我把 cookie 改成 httpOnly 了，构建通过。" {
		t.Errorf("did = %q", result.Did)
	}
}

// 没有 status 但有 blocked，读作失败：一个卡住的成员不会自己写"failed"。
func TestParseReportInfersFailureFromBlocked(t *testing.T) {
	result := parseReport("blocked: 任务给的片段与文件内容不匹配")

	if result.Status != "failed" {
		t.Errorf("status = %q", result.Status)
	}
	if result.Blocked != "任务给的片段与文件内容不匹配" {
		t.Errorf("blocked = %q", result.Blocked)
	}
}

func TestParseReportNormalizesStatusSpellings(t *testing.T) {
	cases := map[string]string{
		"status: Succeeded": "ok",
		"status: DONE":      "ok",
		"status: error":     "failed",
		"status: halted":    "blocked",
		"status: ok":        "ok",
	}
	for input, want := range cases {
		if got := parseReport(input).Status; got != want {
			t.Errorf("parseReport(%q).Status = %q, want %q", input, got, want)
		}
	}
}

func TestParseChecksToleratesACommandWithoutAnExitCode(t *testing.T) {
	result := parseReport("status: ok\nchecks: go vet ./...")
	if len(result.Checks) != 1 || result.Checks[0].Cmd != "go vet ./..." {
		t.Fatalf("checks = %+v", result.Checks)
	}
}

func TestEmptyMemberReportIsNotSuccess(t *testing.T) {
	r := parseReport(" \n")
	if r.Status != "failed" || r.Blocked == "" {
		t.Fatalf("empty report: %+v", r)
	}
}
