package contractimpl

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"gorm.io/gorm"

	"auth/internal/piagent"
	"auth/internal/planmode"
	"auth/internal/tooling"
	"auth/internal/tools"
	"auth/internal/tools/fs"
	"auth/model"
	"auth/service/session"
)

// localRoot is where a session's `local://` names resolve.
//
// Under the OS temp root rather than the working tree: a plan is not a project
// artifact, and a workspace that suddenly grows a plan file is a workspace whose
// diff nobody asked for. The session id keeps two sessions apart.
func localRoot(sessionID string) string {
	return filepath.Join(os.TempDir(), "pinecode-local", sessionID)
}

// planApproved reports whether this session already approved a plan, which is
// what ends plan mode. The log is the record, so a resumed session does not
// start planning again.
func planApproved(db *gorm.DB, sessionID string) bool {
	var count int64
	err := db.Model(&model.SessionEntryModel{}).
		Where("session_id = ? AND type = ?", sessionID, planmode.EntryType).
		Limit(1).Count(&count).Error
	return err == nil && count > 0
}

// planProposal keeps the approved choice pending until all tool calls finish.
type planProposal struct {
	mu      sync.Mutex
	slug    string
	content string
	digest  [sha256.Size]byte
}

func (p *planProposal) propose(ctx context.Context, slug, root string, auto bool, ask tooling.AskQuestions) (string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.slug != "" {
		return "", fmt.Errorf("propose: a plan is already pending")
	}
	name := "local://" + slug + "-plan.md"
	path, err := fs.ResolveLocal(name, root)
	if err != nil {
		return "", err
	}
	body, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("propose: read %s: %w", name, err)
	}
	if strings.TrimSpace(string(body)) == "" {
		return "", fmt.Errorf("propose: %s is empty", name)
	}
	if !auto {
		if ask == nil {
			return "", fmt.Errorf("propose: approval is unavailable")
		}
		answer, err := ask(ctx, []tooling.QuestionPrompt{{
			Header: "Plan approval", Question: string(body),
			Options: []tooling.QuestionOption{{Label: "Approve"}, {Label: "Keep planning"}},
		}})
		if err != nil {
			return "", err
		}
		if answer.Cancelled || len(answer.Answers) != 1 || len(answer.Answers[0]) != 1 || answer.Answers[0][0] != "Approve" {
			return "", fmt.Errorf("propose: the reader did not approve %s", name)
		}
	}
	p.slug = slug
	p.content = string(body)
	p.digest = sha256.Sum256(body)
	return fmt.Sprintf("Approved %s for the next turn (%d bytes). Read it before implementing.", name, len(body)), nil
}

func (p *planProposal) verify(root string) (string, error) {
	name := "local://" + p.slug + "-plan.md"
	path, err := fs.ResolveLocal(name, root)
	if err != nil {
		return "", err
	}
	body, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("verify approved plan %s: %w", name, err)
	}
	if sha256.Sum256(body) != p.digest {
		return "", fmt.Errorf("approved plan %s changed before commit", name)
	}
	return string(body), nil
}

// planToolSurface captures the session's original tool surface before plan mode
// narrows it, and restores it verbatim once a plan is approved.
type planToolSurface struct {
	saved []piagent.AgentTool
}

func enterPlanToolSurface(full []piagent.AgentTool, env *tooling.Env) (planToolSurface, []piagent.AgentTool) {
	saved := make([]piagent.AgentTool, 0, len(full))
	planTools := make([]piagent.AgentTool, 0, len(full))
	for _, tool := range full {
		// Saved surface omits plan-mode-only `propose` so post-approval runs with
		// the normal tool set it would have had outside plan mode.
		if tool.Name() != "propose" {
			saved = append(saved, tool)
		}
		if planToolAllowed(tool.Name(), full, env) {
			planTools = append(planTools, tool)
		}
	}
	return planToolSurface{saved: saved}, planTools
}

func (s planToolSurface) restore() []piagent.AgentTool {
	return append([]piagent.AgentTool(nil), s.saved...)
}

func planToolAllowed(name string, loadout []piagent.AgentTool, env *tooling.Env) bool {
	switch name {
	case "read", "grep", "glob", "list", "write", "edit", "propose", "todowrite", "question", "skill", "webfetch", "websearch":
	default:
		return false
	}
	for _, candidate := range loadout {
		if candidate.Name() == name {
			builtin, ok := candidate.(*tools.Tool)
			return ok && builtin.Env == env
		}
	}
	return false
}

func planApprovalEntry(slug string) session.Entry {
	return session.Entry{Type: planmode.EntryType, Data: planmode.Approval{Slug: slug}}
}
