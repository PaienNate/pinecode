package shell

import (
	"strings"
	"testing"

	"auth/internal/workspace/tooling"
)

func TestInterceptShellCommand(t *testing.T) {
	t.Parallel()

	env := &tooling.Env{BashInterceptor: true}

	blocked := []struct {
		cmd  string
		want string
	}{
		{"cat main.go", "read"},
		{"head -n 20 foo.ts", "read"},
		{"tail -n 50 bar.log", "read"},
		{"grep -rn TODO src/", "grep"},
		{"rg FooBar internal/", "grep"},
		{"find . -name '*.go'", "glob"},
		{"sed -i 's/foo/bar/g' main.go", "edit"},
	}
	for _, tc := range blocked {
		err := interceptShellCommand(tc.cmd, env)
		if err == nil {
			t.Fatalf("expected %q to be intercepted", tc.cmd)
		}
		if !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("expected %q error to mention %q, got %q", tc.cmd, tc.want, err.Error())
		}
	}

	allowed := []string{
		"go test ./...",
		"git status",
		"cat a.txt | wc -l",
		"rg foo src/ | head -n 5",
		"find . -name '*.tmp' -delete",
		"sed 's/a/b/' input.txt",
		"cat <<EOF > out.txt\nhello\nEOF",
	}
	for _, cmd := range allowed {
		if err := interceptShellCommand(cmd, env); err != nil {
			t.Fatalf("expected %q to be allowed, got %v", cmd, err)
		}
	}

	// Disabled interceptor allows everything.
	if err := interceptShellCommand("cat main.go", &tooling.Env{BashInterceptor: false}); err != nil {
		t.Fatalf("expected disabled interceptor to allow cat, got %v", err)
	}
}
