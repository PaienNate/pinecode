package tooling

import "os/exec"

// AdaptCommand adjusts a command that is about to start for the host that runs
// it. Nothing needs adjusting on a desktop server, so this is a no-op.
func AdaptCommand(*exec.Cmd) {}

// DecodeANSI decodes text in the host's active ANSI code page.
//
// A server that runs on Linux has no ANSI code page to decode, so legacy
// encodings are reported as unsupported and the caller keeps the raw bytes.
func DecodeANSI([]byte) (text string, codePage uint32, ok bool) {
	return "", 0, false
}
