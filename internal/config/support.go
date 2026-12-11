package config

// Permission modes. They are plain strings because they travel through the
// contract, the config file and the environment.
const (
	// PermModeAsk asks for approval before each shell command and each file write.
	PermModeAsk = "ask"
	// PermModeAcceptEdits approves file writes but still asks for shell commands.
	PermModeAcceptEdits = "accept_edits"
	// PermModeBypass skips every prompt; use only where the reader trusts the
	// commands a turn may run.
	PermModeBypass = "bypass"
)

// IsPermissionMode reports whether mode is one of the three known permission modes.
func IsPermissionMode(mode string) bool {
	switch mode {
	case PermModeAsk, PermModeAcceptEdits, PermModeBypass:
		return true
	default:
		return false
	}
}
