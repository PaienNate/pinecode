package goal

// Verify never upgrades a failing verdict. The callback starts an independent
// no-tools request on the same evidence, with no access to the first verdict.
func Verify(first Verdict, enabled bool, review func() (Verdict, error)) (Verdict, error) {
	if first.Verdict != "met" {
		return first, nil
	}
	if !enabled {
		first.Reason = "Not independently verified: " + first.Reason
		return first, nil
	}
	second, err := review()
	if err != nil {
		return Verdict{}, err
	}
	if second.Verdict == "met" {
		second.Verified = true
		second.Reason = "Independently verified: " + second.Reason
	}
	return second, nil
}
