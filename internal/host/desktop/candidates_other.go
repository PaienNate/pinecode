//go:build !windows && !darwin && (!linux || android)

package desktop

func platformCandidates() []browserCandidate {
	return nil
}
