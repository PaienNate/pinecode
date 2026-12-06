package goal

import (
	"errors"
	"syscall"

	"auth/internal/llm"
)

func FailurePolicy(err error, prior int) string {
	switch {
	case llm.IsContextOverflow(err):
		return "pause"
	case errors.Is(err, syscall.ENOSPC):
		return "clear"
	}
	switch llm.UpstreamStatus(err) {
	case 401, 403, 404:
		return "clear"
	case 429:
		return "pause"
	}
	if prior < 2 && llm.IsTransientProviderError(err) {
		return "retry"
	}
	return "pause"
}
