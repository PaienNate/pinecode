package prompts

import "testing"

// The rendered prompt is read by a person and by a model, so the system name has
// to be the one they both recognise. An unknown system stays as it came rather
// than disappearing from the prompt.
func TestOSNameReadsLikeAPersonWritesIt(t *testing.T) {
	cases := map[string]string{
		"darwin":  "macOS",
		"windows": "Windows",
		"linux":   "Linux",
		"freebsd": "freebsd",
		"":        "",
	}

	for goos, want := range cases {
		if got := OSName(goos); got != want {
			t.Errorf("OSName(%q) = %q, want %q", goos, got, want)
		}
	}
}

// The shell tool runs `sh` when the configuration names none, and the prompt
// says so: an empty line where the interpreter belongs makes the model write
// commands for a shell that is not there.
func TestShellNameStatesTheFallback(t *testing.T) {
	cases := map[string]string{
		"zsh":     "zsh",
		"  bash ": "bash",
		"":        "sh（宿主默认）",
		"   ":     "sh（宿主默认）",
	}

	for command, want := range cases {
		if got := ShellName(command); got != want {
			t.Errorf("ShellName(%q) = %q, want %q", command, got, want)
		}
	}
}
