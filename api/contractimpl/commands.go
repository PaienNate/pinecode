package contractimpl

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/PaienNate/pineagent/skills"

	"auth/api/contract"
	"auth/internal/llm"
	"auth/model"
	"auth/service/provider"
	"auth/service/session"
	"auth/utils"
)

// customCommand is one markdown command file: a prompt template the reader can
// run with `/name`.
type customCommand struct {
	Name        string
	Description string
	Template    string
}

// commandRoots are the directories custom commands are read from.
//
// They mirror the skill roots with the leaf swapped, so a workspace keeps its
// commands beside the skills it already has rather than in a directory of their
// own.
func commandRoots(dir string) []skills.Root {
	roots := utils.Current().Agent.SkillRoots(dir)
	pluginRoots := getActivePluginsManager().CommandRoots(dir)
	out := make([]skills.Root, 0, len(roots)+len(pluginRoots))
	for _, r := range pluginRoots {
		if r.Scope != skills.ScopeProject {
			out = append(out, r)
		}
	}
	for _, root := range roots {
		if root.Scope != skills.ScopeProject {
			out = append(out, skills.Root{Dir: filepath.Join(filepath.Dir(root.Dir), "command"), Scope: root.Scope})
		}
	}
	for _, r := range pluginRoots {
		if r.Scope == skills.ScopeProject {
			out = append(out, r)
		}
	}
	for _, root := range roots {
		if root.Scope == skills.ScopeProject {
			out = append(out, skills.Root{Dir: filepath.Join(filepath.Dir(root.Dir), "command"), Scope: root.Scope})
		}
	}
	return out
}

// loadCustomCommands reads every `*.md` under the command roots.
//
// A later root wins on a name, which is what lets a project override a global
// command without renaming it.
func loadCustomCommands(dir string) []customCommand {
	byName := map[string]customCommand{}
	order := make([]string, 0, 8)

	for _, root := range commandRoots(dir) {
		entries, err := os.ReadDir(root.Dir)
		if err != nil {
			continue
		}

		for _, entry := range entries {
			if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".md") {
				continue
			}

			path := filepath.Join(root.Dir, entry.Name())
			body, err := os.ReadFile(path)
			if err != nil {
				continue
			}

			name := strings.TrimSuffix(entry.Name(), ".md")
			command := customCommand{Name: name, Template: string(body)}
			command.Description, command.Template = splitCommandFrontmatter(command.Template)

			if _, seen := byName[name]; !seen {
				order = append(order, name)
			}
			byName[name] = command
		}
	}

	out := make([]customCommand, 0, len(order))
	for _, name := range order {
		out = append(out, byName[name])
	}
	return out
}

// splitCommandFrontmatter separates an optional `---` header from the prompt.
func splitCommandFrontmatter(body string) (description string, template string) {
	body = strings.ReplaceAll(body, "\r\n", "\n")
	if !strings.HasPrefix(body, "---\n") {
		return "", body
	}

	rest := strings.TrimPrefix(body, "---\n")
	end := strings.Index(rest, "\n---")
	if end < 0 {
		return "", body
	}

	for _, line := range strings.Split(rest[:end], "\n") {
		key, value, ok := strings.Cut(line, ":")
		if !ok || strings.TrimSpace(key) != "description" {
			continue
		}
		description = strings.Trim(strings.TrimSpace(value), `"'`)
	}

	return description, strings.TrimPrefix(rest[end+4:], "\n")
}

// commandList answers the composer's slash menu.
//
// The built-in commands the composer can run itself — a model switch, a tab —
// are not repeated here: this is the set only the server can offer, which is the
// custom command files and the skills the workspace has.
func (d Deps) commandList(in any) (any, error) {
	dir, err := d.resolve(requestedDirectory(in))
	if err != nil {
		return nil, err
	}

	goalDesc := "Set, inspect, pause, resume, or clear a session goal"
	prewalkDesc := "Arm, restart, or cancel a one-shot model handoff (/prewalk [provider/model] [prompt] | restart | off)"
	planDesc := "Toggle or inspect read-only plan mode"
	data := []contract.CommandInfo{
		{Name: "goal", Description: &goalDesc},
		{Name: "prewalk", Description: &prewalkDesc},
		{Name: "plan", Description: &planDesc},
	}
	seen := map[string]bool{"goal": true, "prewalk": true, "plan": true}

	// Custom commands take precedence over skills on name collisions, matching sessionCommand.
	for _, command := range loadCustomCommands(dir) {
		if seen[command.Name] {
			continue
		}
		seen[command.Name] = true
		description := command.Description
		data = append(data, contract.CommandInfo{
			Name:        command.Name,
			Description: &description,
		})
	}

	all, disabled := d.skillCatalogItems(dir)
	sort.SliceStable(all, func(i, j int) bool { return all[i].Name < all[j].Name })
	for _, skill := range all {
		if _, off := disabled[skill.Name]; off || seen[skill.Name] {
			continue
		}
		seen[skill.Name] = true
		description := skill.Description
		data = append(data, contract.CommandInfo{
			Name:        skill.Name,
			Description: &description,
		})
	}

	// Merge slash commands advertised by connected ACP agents, tagged with
	// their owning providerID so the composer only exposes ACP-exclusive
	// commands (e.g. /grill-me, /boost, /teamwork, /browser) when that exact
	// ACP provider is selected — never leaking them onto direct API models or
	// other ACP providers.
	if rdb, rerr := d.rdb(); rerr == nil {
		if rows, perr := provider.List(rdb); perr == nil {
			for _, row := range rows {
				if row.Type != "acp" || !row.Enabled {
					continue
				}
				acpCmds := llm.ACPAvailableCommandsFor(row.Name)
				if len(acpCmds) == 0 {
					continue
				}
				sort.SliceStable(acpCmds, func(i, j int) bool { return acpCmds[i].Name < acpCmds[j].Name })
				provSeen := map[string]bool{}
				pid := contract.ProviderID(row.ID)
				for _, cmd := range acpCmds {
					if seen[cmd.Name] || provSeen[cmd.Name] {
						continue
					}
					provSeen[cmd.Name] = true
					description := cmd.Description
					providerID := pid
					data = append(data, contract.CommandInfo{
						Name:        cmd.Name,
						Description: &description,
						ProviderID:  &providerID,
					})
				}
			}
		}
	}

	out := &contract.CommandListResponse{}
	out.Body = contract.CommandListResponseBody{
		Data:     data,
		Location: contract.LocationPublicRef{Directory: contract.AbsolutePath(dir)},
	}
	return out, nil
}

// sessionCommand runs a slash command as a turn.
//
// A command is a prompt template, so running one is a prompt: `$ARGUMENTS` is
// replaced with what the reader typed after the name. A skill command pulls the
// skill into the turn the same way the model would, by naming it in the prompt.
func (d Deps) sessionCommand(ctx context.Context, in any) (any, error) {
	req, ok := in.(*contract.SessionCommandRequest)
	if !ok {
		return nil, humaBadRequest("invalid command request")
	}

	name := strings.TrimSpace(req.Body.Name)
	if name == "" {
		return nil, humaBadRequest("command name is required")
	}

	sessionID := string(req.SessionID)
	db, err := d.db()
	if err != nil {
		return nil, err
	}
	row, err := d.sessionAt(db, sessionID)
	if err != nil {
		return nil, err
	}

	arguments := strings.TrimSpace(req.Body.Text)
	if name == "goal" {
		res, err := d.goalCommand(db, sessionID, arguments)
		if err != nil {
			return nil, err
		}
		text := "No active goal."
		if g := res.Body.Data; g != nil {
			text = strings.TrimSpace(g.Status + ": " + g.Objective + " " + g.Reason)
		}
		publishCommandNotice(sessionID, "goal", text)
		return &contract.SessionCommandResponse{}, nil
	}
	if name == "prewalk" {
		notice, followUp, err := d.prewalkCommandWithPrompt(db, sessionID, arguments)
		if err != nil {
			return nil, err
		}
		publishCommandNotice(sessionID, "prewalk", notice)
		if followUp == "" {
			return &contract.SessionCommandResponse{}, nil
		}
		text := followUp
		if len(req.Body.AttachmentReferences) > 0 {
			text += "\n\n" + strings.Join(req.Body.AttachmentReferences, "\n")
		}
		body := contract.SessionPromptRequestBody{
			Text:     text,
			Delivery: req.Body.Delivery,
			Agents:   req.Body.Agents,
			Files:    req.Body.Files,
			Skills:   req.Body.Skills,
		}
		if _, err := d.admitUserPrompt(ctx, db, row, body); err != nil {
			return nil, err
		}
		return &contract.SessionCommandResponse{}, nil
	}
	if name == "plan" {
		text, err := d.planCommand(db, sessionID, arguments)
		if err != nil {
			return nil, err
		}
		publishCommandNotice(sessionID, "plan", text)
		return &contract.SessionCommandResponse{}, nil
	}
	text := ""

	for _, command := range loadCustomCommands(row.Directory) {
		if command.Name != name {
			continue
		}
		template := command.Template
		if strings.Contains(template, "$ARGUMENTS") {
			text = strings.ReplaceAll(template, "$ARGUMENTS", arguments)
		} else if arguments != "" {
			// A template that takes no placeholder still gets what the reader
			// typed, appended rather than silently dropped.
			text = strings.TrimSpace(template + "\n\n" + arguments)
		} else {
			text = template
		}
		break
	}

	if text == "" {
		all, disabled := d.skillCatalogItems(row.Directory)
		if teamName := strings.TrimSpace(row.Team); teamName != "" {
			if team, ok := agentConfig().Team(teamName); ok {
				all = skills.Only(all, team.Leadership.Scope.Skills)
			}
		}
		skill, found := skills.Find(all, name)
		if !found {
			// Forward slash commands to ACP agents when the session runs on an
			// ACP provider (scoped to that provider so multiple ACP agents do
			// not leak commands across providers).
			if acpProv, isACP := sessionACPProvider(db, row.Model); isACP || llm.HasACPCommandFor(acpProv.Name, name) {
				text = "/" + name
				if arguments != "" {
					text += " " + arguments
				}
			} else {
				return nil, humaNotFound("command not found: " + name)
			}
		} else {
			if _, off := disabled[skill.Name]; off {
				return nil, humaBadRequest("skill is disabled: " + name)
			}

			text = "Use the skill `" + skill.Name + "` for this request."
			if arguments != "" {
				text += "\n\n" + arguments
			}
		}
	}

	if len(req.Body.AttachmentReferences) > 0 {
		text += "\n\n" + strings.Join(req.Body.AttachmentReferences, "\n")
	}

	prompt := &contract.SessionPromptRequest{
		SessionID: req.SessionID,
		Body: contract.SessionPromptRequestBody{
			Text:     text,
			Delivery: req.Body.Delivery,
			Agents:   req.Body.Agents,
			Files:    req.Body.Files,
			Skills:   req.Body.Skills,
		},
	}

	if _, err := d.sessionPrompt(ctx, prompt); err != nil {
		return nil, err
	}

	return &contract.SessionCommandResponse{}, nil
}

func sessionACPProvider(db *gorm.DB, sessionModel string) (model.ProviderModel, bool) {
	if db == nil {
		return model.ProviderModel{}, false
	}
	rows, err := provider.List(db)
	if err != nil {
		return model.ProviderModel{}, false
	}
	selected, _, err := pickProviderModel(rows, sessionModel)
	if err != nil {
		return model.ProviderModel{}, false
	}
	if selected.Enabled && selected.Type == "acp" {
		return selected, true
	}
	return model.ProviderModel{}, false
}

// publishCommandNotice surfaces a local slash-command result (such as /plan,
// /prewalk, or /goal status) on the live session timeline without writing it
// into the LLM conversation transcript.
func publishCommandNotice(sessionID, command, text string) {
	trimmed := strings.TrimSpace(text)
	if sessionID == "" || trimmed == "" {
		return
	}
	contract.PublishTypedEvent("session.synthetic", map[string]any{
		"sessionID":   sessionID,
		"text":        trimmed,
		"description": "/" + command + ": " + trimmed,
		"metadata":    map[string]any{"source": "command", "command": command},
	})
}

// finishSlashPrompt resolves a slash command submitted through session.prompt
// without leaving an orphaned optimistic outbox item or stuck "running" status.
func (d Deps) finishSlashPrompt(sid string, clientID *contract.SessionMessageID, command, text string) *contract.SessionPromptResponse {
	id := newMessageID()
	if clientID != nil && strings.TrimSpace(string(*clientID)) != "" {
		id = string(*clientID)
	}
	contract.PublishTypedEvent("session.inbox.cancelled", map[string]any{
		"sessionID": sid,
		"inboxID":   id,
	})
	publishCommandNotice(sid, command, text)
	return admittedPrompt(id, sid, "steer", text, time.Now().UnixMilli())
}

// sessionAt loads the session a turn will run in.
func (d Deps) sessionAt(db *gorm.DB, sessionID string) (*model.SessionModel, error) {
	row, err := session.Get(db, sessionID)
	if err != nil {
		if errors.Is(err, session.ErrNotFound) {
			return nil, sessionNotFound(sessionID)
		}
		return nil, err
	}
	return row, nil
}
