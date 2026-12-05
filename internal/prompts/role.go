package prompts

import (
	_ "embed"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Role names one seat inside a cadre team. A session that holds no seat renders
// the mode template alone, exactly as before this package grew role blocks.
const (
	// RoleLeader is the seat that plans, splits work and reviews. It has no
	// direct write tool.
	RoleLeader = "leader"

	// RoleStaff is a single-use member: it does one task, reports five fields,
	// and is discarded.
	RoleStaff = "staff"
)

const (
	fileLeader = "leader.md"
	fileWorker = "worker.md"
)

//go:embed leader.md
var defaultLeaderPrompt string

//go:embed worker.md
var defaultWorkerPrompt string

// RoleSource returns the source of a role block: the file named for the role
// under tpl.Dir when a directory is configured, the built-in one otherwise.
//
// Like the mode templates, it is text/template source, so the block sees the
// same TemplateData the mode template does — that is how the leader reads its
// roster through {{.Subagents}}.
func RoleSource(role string, tpl Templates) (string, error) {
	file, embedded, err := roleFile(role)
	if err != nil {
		return "", err
	}

	if value, ok := tpl.Overrides[role]; ok {
		return value, nil
	}
	dir := strings.TrimSpace(tpl.Dir)
	if dir == "" {
		return embedded, nil
	}

	path := filepath.Join(dir, file)
	data, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("read role prompt %q: %w", path, err)
	}
	return string(data), nil
}

// DefaultRoleSource returns the built-in role block, so a settings page can show
// what an operator would be overriding.
func DefaultRoleSource(role string) (string, error) {
	_, embedded, err := roleFile(role)
	return embedded, err
}

func roleFile(role string) (string, string, error) {
	switch role {
	case RoleLeader:
		return fileLeader, defaultLeaderPrompt, nil
	case RoleStaff:
		return fileWorker, defaultWorkerPrompt, nil
	default:
		return "", "", fmt.Errorf("unknown role %q", role)
	}
}
