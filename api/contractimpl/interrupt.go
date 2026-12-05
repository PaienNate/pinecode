package contractimpl

import (
	"context"
	"strings"

	"auth/api/contract"
)

// sessionInterrupt stops the session's running turn.
//
// This is the operation the composer calls when the reader presses Stop: the
// send button turns into a stop button while a turn runs, and pressing it has
// to end the turn rather than let it run to completion. The turn is reachable
// because prompt registers its agent for exactly as long as it runs.
//
// An interrupt that finds nothing running reports `interrupted: false` instead
// of failing. A repeated Stop, or a Stop that races the turn's own end, is a
// reader clicking a button that is already doing what it asks — an error toast
// would be a lie, and the composer uses the false to know it must not take the
// reader's prompt back.
func (d Deps) sessionInterrupt(_ context.Context, in any) (any, error) {
	req, ok := in.(*contract.SessionInterruptRequest)
	if !ok {
		return nil, humaBadRequest("invalid interrupt request")
	}

	sessionID := string(req.SessionID)

	// `resume` is how the composer says what to do with the input it had queued
	// behind this turn. Only an explicit `false` drops it: a client that omits
	// the parameter, or sends anything else, is asking for the queue to survive
	// so the next turn still answers what the reader typed.
	if strings.TrimSpace(req.Resume) == "false" {
		if run := d.Runs.active(sessionID); run != nil {
			run.agent.ClearQueues()
		}
	}

	interrupted := d.Runs.interrupt(sessionID)

	return &contract.SessionInterruptResponse2{
		Body: contract.SessionInterruptResponse{Interrupted: interrupted},
	}, nil
}
