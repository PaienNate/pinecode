package tooling

// DecodeANSI decodes text in the host's active ANSI code page.
//
// A server that runs on Linux has no ANSI code page to decode, so legacy
// encodings are reported as unsupported and the caller keeps the raw bytes.
func DecodeANSI([]byte) (text string, codePage uint32, ok bool) {
	return "", 0, false
}
