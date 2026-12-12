package llm

import "auth/internal/llm/clientpreset"

// presetHeaders merges a row's simulated client fingerprint with the row's own
// headers, the latter winning name by name.
//
// It is the single place the "preset, then the row on top" order is decided, so
// the chat, Responses and model-listing paths cannot disagree about which one
// wins. An empty preset returns the row's headers untouched (the same map, so a
// caller that only reads is unaffected).
func presetHeaders(preset string, headers map[string]string) map[string]string {
	if preset == "" {
		return headers
	}
	return clientpreset.Merge(preset, headers)
}
