package contractimpl

import (
	"context"
	"strings"
)

// languageKey carries the browser's declared reply language from the request
// that started a turn to the worker that builds its prompt.
type languageKey struct{}

// preferredLanguage is the language tag the client declared, or empty when it
// declared none.
func preferredLanguage(ctx context.Context) string {
	tag, _ := ctx.Value(languageKey{}).(string)
	return tag
}

// withPreferredLanguage records the first usable tag of an Accept-Language
// header.
//
// The app's own language setting lives in the browser and never reaches the
// server, so this header is the closest available signal. It is a hint for the
// prompt, never an identity decision, and a missing one leaves the prompt asking
// the model to follow the user's message.
func withPreferredLanguage(ctx context.Context, header string) context.Context {
	tag := primaryLanguage(header)
	if tag == "" {
		return ctx
	}

	return context.WithValue(ctx, languageKey{}, tag)
}

// primaryLanguage takes the first tag that names a language, dropping quality
// weights and the wildcard.
func primaryLanguage(header string) string {
	for _, part := range strings.Split(header, ",") {
		tag := strings.TrimSpace(strings.SplitN(part, ";", 2)[0])
		if tag == "" || tag == "*" {
			continue
		}
		return tag
	}

	return ""
}
