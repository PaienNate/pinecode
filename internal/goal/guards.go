package goal

func (g State) NextKind() string {
	if g.Status != "active" {
		return ""
	}
	if g.TokenBudget > 0 && g.TokensUsed >= g.TokenBudget {
		return "wrapup"
	}
	if g.LastCheck != nil {
		return "continue"
	}
	return "kickoff"
}
func EndBudget(g State) State { g.Status = "paused"; g.Reason = "Token budget exhausted"; return g }
func Advance(g State, v Verdict, successfulTools, maxStalls int) State {
	last := g.LastCheck
	g.LastCheck = &v
	g.Reason = v.Reason
	switch v.Verdict {
	case "met":
		g.Status = "complete"
	case "needs_user", "impossible":
		g.Status = "paused"
	default:
		if successfulTools > 0 {
			g.Rounds = 0
			g.Stalls = 0
		} else {
			g.Rounds++
			if last != nil && last.Reason == v.Reason {
				g.Stalls++
			} else {
				g.Stalls = 1
			}
		}
		if v.NextStep != "" {
			g.Reason += "\n" + v.NextStep
		}
		switch {
		case g.Rounds >= g.MaxRounds:
			g.Status = "paused"
			g.Reason = "Continuation limit reached"
		case g.Stalls >= maxStalls:
			g.Status = "paused"
			g.Reason = "Repeated lack of progress: " + v.Reason
		}
	}
	return g
}
