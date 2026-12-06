package contractimpl

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"log"

	"gorm.io/gorm"

	"auth/api/contract"
	"auth/internal/agent"
	hookspkg "auth/internal/hooks"
	"auth/internal/llm"
	"auth/internal/mcp"
	"auth/internal/permission"
	"auth/internal/piagent"
	"auth/internal/piagentcoddy"
	"auth/internal/prompts"
	"auth/internal/skills"
	"auth/internal/statistics"
	"auth/internal/tooling"
	"auth/internal/tools"
	"auth/model"
	"auth/service/provider"
	"auth/service/session"
	"auth/utils"
)

// replayLimit bounds how much history a prompt replays into the agent.
const replayLimit = 2000

// systemPromptFor appends this turn's tool and skill catalogs to the base prompt.
//
// The tool catalog is names only. Every tool's description already travels in
// its schema on the same request, so writing it here as well sent the same text
// twice; the duplication was worst exactly where it cost most, since the MCP
// tools carry paragraph-length descriptions.
func systemPromptFor(loadout []piagent.AgentTool, skillCatalog string) string {
	return promptWithCatalog(prompts.Default("agent"), loadout, skillCatalog)
}

func promptWithCatalog(base string, loadout []piagent.AgentTool, skillCatalog string) string {
	if len(loadout) == 0 && skillCatalog == "" {
		return base
	}

	var prompt strings.Builder
	prompt.WriteString(strings.TrimRight(base, "\n"))

	if skillCatalog != "" {
		prompt.WriteString("\n\n<skills>\n")
		prompt.WriteString(skillCatalog)
		prompt.WriteString("\n</skills>")
	}

	// Tools travel with their descriptions and schemas, in the reference prompt's
	// own layout, so a model reads what each tool is for before it reads the wire
	// declaration the provider carries beside it.
	if len(loadout) > 0 {
		prompt.WriteString("\n\n# Tools\n")
		for _, tool := range loadout {
			prompt.WriteString("\n## ")
			prompt.WriteString(tool.Name())
			prompt.WriteString("\n\n")
			if description := strings.TrimSpace(tool.Description()); description != "" {
				prompt.WriteString(description)
				prompt.WriteString("\n\n")
			}
			prompt.WriteString("```json\n")
			prompt.WriteString(toolDeclaration(tool))
			prompt.WriteString("\n```")
		}
	}

	return strings.TrimRight(prompt.String(), "\n")
}

// toolDeclaration is the name and schema a model reads in the tool reference.
//
// The schema is passed through as it is: it is already JSON Schema, which is
// what the rest of the request carries.
func toolDeclaration(tool piagent.AgentTool) string {
	encoded, err := json.Marshal(map[string]any{
		"name":       tool.Name(),
		"parameters": json.RawMessage(tool.Parameters()),
	})
	if err != nil {
		return string(tool.Parameters())
	}

	return string(encoded)
}

// skillRoots names where a session looks for skills.
//
// The bundled set ships with the server; the shared `npx skills` directory, this
// agent's own home and the workspace's copies let a reader add their own, and a
// later root replaces an earlier skill of the same name.
func skillRoots(cwd string) []skills.Root {
	return utils.Current().Agent.SkillRoots(cwd)
}

// skillList is every skill this turn may pull in: the bundled set, everything the
// roots hold, minus the ones the user switched off.
//
// It is the same list the settings page shows, built the same way, so a skill the
// page reports as on is one the model can actually load.
func availableSkills(cwd string) []skills.Skill {
	loaded := skills.Merge(skills.Bundled(), skills.LoadScoped(skillRoots(cwd)))
	disabled := skills.ReadDisabled(utils.Current().Agent.DisabledSkillsFile())

	return skills.Filter(loaded, disabled)
}

// executePrompts runs a claimed batch independently of the submitting HTTP request.
func (d Deps) executePrompts(ctx context.Context, db *gorm.DB, sessionID string, w *goalWork) error {
	row, err := d.sessionAt(db, sessionID)
	if err != nil {
		return err
	}
	turnTeam, err := d.resolveTeamTurn(db, row)
	if err != nil {
		return err
	}
	providers, err := provider.List(db)
	if err != nil {
		return err
	}
	providerRow, modelID, err := pickProviderModel(providers, row.Model)
	if err != nil {
		return humaBadRequest(err.Error())
	}

	// The model's stored settings are what carry its reasoning level and token
	// budget to the adapter; an unconfigured model keeps the backend defaults.
	modelSettings, _ := agentConfig().ModelSettingsFor(modelReference(providerRow, modelID))
	modelSettings = applySessionVariant(modelSettings, row.Model)
	streamProvider, err := llm.NewProvider(providerInputFromRow(providerRow, modelID, modelSettings))
	if err != nil {
		return humaBadRequest(fmt.Sprintf("provider %s: %v", providerRow.Name, err))
	}

	ctx, stats := statistics.Begin(ctx, d.Statistics, statistics.Event{Session: sessionID, Project: row.ProjectID, Provider: providerRow.Name, Model: modelID, Source: "workbench", Requests: 1}, func(err error) { log.Printf("record workbench statistics: %v", err) })
	defer stats.Finish()

	// The context budget this turn folds against. The model's own setting wins,
	// then the window its provider reports, then the default.
	contextWindow, _ := effectiveWindow(modelSettings, providerRow, modelID)
	if turnTeam != nil && turnTeam.Team.Leadership.Lead.ContextWindowOverride > 0 {
		contextWindow = turnTeam.Team.Leadership.Lead.ContextWindowOverride
	}
	compactionConfig := agentConfig().Compaction
	compactionEnabled := compactionConfig.Auto == nil || *compactionConfig.Auto
	keepRecentTokens := agent.DefaultKeepRecentTokens

	// Fold before the request is built when the window is already close to full.
	// A plain answer with no tool call ends a run without ever reaching
	// PrepareNextTurn, so the between-steps check alone would let a conversation
	// of ordinary questions grow past the window without ever folding.
	if compactionEnabled {
		compactBeforePrompt(ctx, db, sessionID, streamProvider, modelID,
			contextWindow, agent.DefaultReserveTokens, agent.DefaultThresholdPercent, keepRecentTokens)
	}

	replayed, err := replayMessages(db, sessionID)
	if err != nil {
		return err
	}

	var initial []piagent.AgentMessage
	if w.synthetic {
		initial, err = d.goalInput(db, sessionID, w)
	} else {
		initial, err = d.claimPrompts(db, sessionID, "input")
	}
	if err != nil || len(initial) == 0 {
		return err
	}
	beforeSnapshot := d.captureTurn(ctx, row.Directory)
	if !w.synthetic {
		for _, message := range initial {
			if text := titleText(message); text != "" {
				startSessionTitle(db, *row, text)
				break
			}
		}
	}
	// The loadout is per turn: the session's working directory decides where a
	// relative path points, so the tools carry this session's environment.
	// The shell comes from the agent's configuration, so a reader who picks one
	// in the settings runs the commands they expect.
	toolEnv := &tooling.Env{CWD: row.Directory, Shell: agentConfig().Shell.Command}
	if root, err := d.fileRoot(row.Directory); err == nil {
		root.Close()
		toolEnv.CanvasSession = sessionID
	}
	// The catalog is what the model sees of the skills; a body is only read when
	// it asks for one.
	//
	// A session handed to a cadre team runs as a seat: its group decides what it
	// may know. A session on a single model keeps the face and the catalog it
	// always had, which is why the team resolution happens after the defaults.

	available := availableSkills(row.Directory)
	if turnTeam != nil {
		available = skills.Only(available, turnTeam.Team.Leadership.Scope.Skills)
	}
	skillCatalog := skills.Catalog(available)
	toolEnv.LoadSkillBody = func(name string) (string, []string, bool) {
		skill, ok := skills.Find(available, name)
		if !ok {
			return "", skills.Names(available), false
		}
		return skill.Content, skills.Names(available), true
	}
	// The question tool blocks on this until the reader answers in the UI.
	toolEnv.AskQuestions = askQuestions(sessionID)
	// The turn waits a bounded moment for servers still handshaking, so a server
	// that is slow to start contributes its tools to this turn when it can, and
	// costs the turn nothing when it cannot.
	mcp.Flush(ctx, row.Directory)

	face := tools.Face{}
	if turnTeam != nil {
		face = turnTeam.Face
	}
	loadout := tools.Loadout(toolEnv, d.searchFace(face))
	if turnTeam != nil {
		loadout = append(loadout, delegationTool(turnTeam.Tool, toolEnv))
	}

	// Three layers: the mode prompt every session gets, the seat's role block,
	// and the roster a lead reads. An ordinary session stops at the first.
	templates, err := readTemplates(db)
	if err != nil {
		return err
	}
	// The data is built once and shared by the mode template and the role block,
	// so a leader and an ordinary session read the same environment.
	templateData := prompts.TemplateData{
		CWD:      row.Directory,
		OS:       prompts.OSName(runtime.GOOS),
		Shell:    prompts.ShellName(agentConfig().Shell.Command),
		Language: prompts.LanguageLabel(preferredLanguage(ctx)),
	}
	base, err := prompts.RenderSource("agent", prompts.Source("agent", templates.Overrides), templateData)
	if err != nil {
		return err
	}
	turnPrompt := promptWithCatalog(base, loadout, skillCatalog)
	if turnTeam != nil {
		turnPrompt, err = agent.SystemPrompt(agent.SystemPromptRequest{
			Role:      agent.RoleLeader,
			Base:      turnPrompt,
			Templates: templates,
			Data:      templateData,
			Staff:     turnTeam.Roster,
		})
		if err != nil {
			return err
		}
	}

	// The turn streams to the client as it is produced: one step per assistant
	// message, with the text, reasoning and tool blocks inside it, and one log
	// entry at the end under the same id the stream used. A reload therefore
	// reads the row the stream already built instead of a second copy of it.
	turn := &streamTurn{
		sessionID: sessionID,
		agent:     contract.AgentID(row.AgentID),
		model:     contract.ModelRef{ID: modelID, ProviderID: contract.ProviderID(providerRow.ID)},
	}
	// The policy this turn runs under: the operator's mode, then what the project
	// already approved.
	policy := permissionSet(db, row.ProjectID)

	// Background context this turn shows the model but never stores. One entry per
	// kind of live state; the plan comes first because it is what decides whether
	// the model is still working on the task it was given.
	turnReminders := []agent.ReminderProvider{
		agent.TodoReminderProvider{},
	}

	// The operator's hooks for this turn, compiled once. A turn holds the set it
	// started with, so a reload changes the next turn rather than the rules a call
	// already in flight was judged by.
	turnHookSet := turnHooks()

	// A Stop hook may force one more turn, and exactly one. Without the bound, a
	// hook whose condition never comes true would keep the session running until
	// the reader closed the tab; with it, the hook gets to say "not finished" once
	// and the loop then honours the model.
	stopHookContinued := false

	// SessionStart is observational: it runs before the first tool call and its
	// answer is not consulted, which is what a deployment uses it for (recording
	// that a session began, seeding a branch note).
	if !turnHookSet.Empty() && turnHookSet.Count(hookspkg.EventSessionStart) > 0 {
		turnHookSet.Dispatch(ctx, hookspkg.EventSessionStart, hookspkg.Input{
			SessionID:  sessionID,
			ProjectDir: row.Directory,
			Source:     "startup",
		})
	}

	agent := piagent.NewAgent(piagent.AgentOptions{
		SteeringSource: func() ([]piagent.AgentMessage, error) { return d.claimPrompts(db, sessionID, "steer") }, FollowUpSource: func() ([]piagent.AgentMessage, error) { return d.claimPrompts(db, sessionID, "input") },
		SessionID: sessionID,
		// Tool failures come back as error results, so a bad call is something the
		// model can read and correct rather than a turn that dies.
		Validate: tools.Validator{},
		// Superseded tool results are rewritten for the request only: the stored
		// transcript keeps every page a reader could ask for again. The plan rides
		// along the same way, which is why it is appended here and never stored:
		// the todo tool keeps no server state, so the transcript stays the single
		// source of truth and a reminder cannot be replayed as if the person had
		// said it.
		TransformContext: func(messages []piagent.AgentMessage) ([]piagent.AgentMessage, error) {
			messages = agent.EvictResults(messages, evictionOptions())
			return agent.InjectReminders(messages, turnReminders), nil
		},
		// Between turns is where the context has just grown by a whole response
		// and its tool results, so that is where the threshold is checked. A fold
		// that cannot run never fails the turn.
		PrepareNextTurn: func(ctx context.Context, turn piagent.AgentTurnContext) (*piagent.AgentLoopTurnUpdate, error) {
			if !compactionEnabled {
				return nil, nil
			}

			return autoCompact(
				ctx, db, sessionID, streamProvider, modelID,
				contextWindow,
				agent.DefaultReserveTokens,
				agent.DefaultThresholdPercent,
				keepRecentTokens,
				turn,
			)
		},
		// A provider that refused the request as too large gets one fold and one
		// retry. The tail is kept when it fits, so the exchange being answered
		// survives the recovery.
		RecoverOverflow: func(ctx context.Context, turn piagent.AgentTurnContext) (*piagent.AgentLoopTurnUpdate, error) {
			if _, err := runCompaction(ctx, db, sessionID, streamProvider, compactionSettings{
				keepRecentTokens: keepRecentTokens,
				force:            true,
				model:            modelID,
			}); err != nil {
				return nil, err
			}

			messages, err := replayMessages(db, sessionID)
			if err != nil {
				return nil, err
			}

			return &piagent.AgentLoopTurnUpdate{
				Context: &piagent.AgentContext{Messages: messages, Tools: turn.Context.Tools},
			}, nil
		},
		// Every call passes the reader once. Allowed actions run, denied ones come
		// back to the model as a refusal, and the rest wait for an answer.
		BeforeToolCall: func(ctx context.Context, call piagent.BeforeToolCallContext) (piagent.BeforeToolCallResult, error) {
			// An operator's hook answers before the reader is asked, and its refusal
			// is final: a rule written in the deployment's config is exactly the kind
			// of thing that must not be clickable away.
			if refused, reason := refusedByHook(ctx, turnHookSet, hookspkg.EventPreToolUse,
				hookInput(ctx, sessionID, row.Directory, call.ToolCall.Name, call.Args)); refused {
				return piagent.BeforeToolCallResult{Block: true, Reason: reason}, nil
			}

			action, resources, save := permissionForTool(call.ToolCall.Name, call.Args, row.Directory)
			decision := permissions.Ask(ctx, permission.Request{
				SessionID: sessionID,
				Action:    action,
				Resources: resources,
				Save:      save,
				Source: &permission.Source{
					Type:      "tool",
					MessageID: turn.id,
					ID:        call.ToolCall.ID,
				},
			}, policy, unattendedTurn())
			if decision == permission.Reject {
				return piagent.BeforeToolCallResult{
					Block:  true,
					Reason: "The reader declined this call. Do not repeat it; ask what to do instead.",
				}, nil
			}

			return piagent.BeforeToolCallResult{}, nil
		},
		// After a call an operator may add a note beside its result: a hook that
		// reformatted the file, the branch being worked on, what an audit found. It
		// rides on the result rather than arriving as its own message, so a hook can
		// never change the shape of the transcript a provider has to accept.
		AfterToolCall: func(ctx context.Context, call piagent.AfterToolCallContext) (piagent.AfterToolCallResult, error) {
			if turnHookSet.Empty() {
				return piagent.AfterToolCallResult{}, nil
			}

			decision := turnHookSet.Dispatch(ctx, hookspkg.EventPostToolUse,
				hookInput(ctx, sessionID, row.Directory, call.ToolCall.Name, call.Args))

			return addHookContext(piagent.AfterToolCallResult{}, decision.AdditionalContext), nil
		},
		// Stop runs when the turn is about to end. A hook that refuses forces one
		// more turn, which is how a deployment says "the tree is dirty, keep going"
		// without editing the agent. It is allowed to do that once per turn: a hook
		// whose condition never clears would otherwise keep the session running
		// until the reader closed the tab.
		FinishTurn: func(ctx context.Context, turn piagent.AgentTurnContext) (*piagent.AgentTurnDecision, error) {
			if turnHookSet.Empty() || stopHookContinued ||
				turnHookSet.Count(hookspkg.EventStop) == 0 {
				return nil, nil
			}

			decision := turnHookSet.Dispatch(ctx, hookspkg.EventStop, hookspkg.Input{
				SessionID:  sessionID,
				ProjectDir: row.Directory,
				Reason:     "turn_end",
			})
			if decision.Allowed() {
				return nil, nil
			}

			stopHookContinued = true
			contract.PublishTypedEvent("session.hook.stop", map[string]any{
				"sessionID": sessionID,
				"reason":    decision.Reason,
			})

			return &piagent.AgentTurnDecision{End: false}, nil
		},
		// The adapter is handed the one provider this turn resolved to. Resolving
		// per turn is what lets a session switch models without a restart.
		StreamFn: piagentcoddy.NewStreamFn(func(piagent.ModelRef) (llm.Provider, error) {
			return streamProvider, nil
		}),
		InitialState: &piagent.AgentInitialState{
			SystemPrompt: turnPrompt,
			Model: piagent.ModelRef{
				ID:       modelID,
				Provider: providerRow.ID,
				API:      providerRow.Type,
				BaseURL:  providerRow.BaseURL,
			},
			Messages: replayed,
		},
	})
	if w.kind == "wrapup" {
		loadout = nil
	}
	agent.SetTools(loadout)

	appendErrors := make([]error, 0, 1)
	agent.Subscribe(func(_ context.Context, event piagent.AgentEvent) error {
		switch event.Type {
		case piagent.EventTurnEnd:
			turn.end(event.Message)
			return nil
		case piagent.EventMessageStart:
			if _, ok := assistantOf(event.Message); !ok {
				return nil
			}
			turn.start()
			return nil

		case piagent.EventMessageUpdate:
			if event.AssistantMessageEvent != nil {
				turn.stream(*event.AssistantMessageEvent)
			}
			return nil

		case piagent.EventToolExecutionUpdate:
			contract.PublishTypedEvent("session.tool.progress", map[string]any{
				"sessionID":          sessionID,
				"assistantMessageID": turn.id,
				"id":                 event.ToolCallID,
				"metadata":           objectOf(event.PartialResult),
			})
			return nil

		case piagent.EventToolExecutionEnd:
			if !event.IsError {
				w.tools++
			}
			// The tool's own content is the answer the reader wants, so a failed
			// execution still publishes what it produced alongside the error.
			if event.IsError {
				contract.PublishTypedEvent("session.tool.failed", map[string]any{
					"sessionID":          sessionID,
					"assistantMessageID": turn.id,
					"id":                 event.ToolCallID,
					"error":              map[string]any{"type": "tool.execution", "message": string(event.Result)},
					"executed":           true,
				})
				return nil
			}
			var result struct{ Details map[string]any }
			result.Details = map[string]any{}
			if event.ToolName == "subagent" {
				if err := json.Unmarshal(event.Result, &result); err != nil {
					return err
				}
			}
			if result.Details == nil {
				result.Details = map[string]any{}
			}
			contract.PublishTypedEvent("session.tool.success", map[string]any{
				"sessionID":          sessionID,
				"assistantMessageID": turn.id,
				"id":                 event.ToolCallID,
				"metadata":           result.Details,
				"content":            toolContentOf(event.Result),
				"executed":           true,
			})
			return nil

		case piagent.EventMessageEnd:
			// The prompt row was written above, under the id the composer knows.
			if event.Message == nil || event.Message.Role() == "user" {
				return nil
			}

			// A stream the reader stopped leaves behind the placeholder pi opened
			// for it. It carries no content; the abort record the agent writes in
			// its place is the row this turn should keep.
			if emptyPending(event.Message) {
				return nil
			}

			encoded, err := piagent.EncodeAgentMessage(event.Message)
			if err != nil {
				appendErrors = append(appendErrors, err)
				return nil
			}

			stopped := false
			if active := d.Runs.active(sessionID); active != nil {
				stopped = active.wasAborted()
			}

			entryID := ""
			payload := json.RawMessage(encoded)
			a, assistant := assistantOf(event.Message)
			if assistant {
				turn.finishStream()
				entryID = turn.id
				payload = turn.stamped(finishedPayload(encoded, stopped))
			}
			if w.state != nil {
				var tagged map[string]json.RawMessage
				if err := json.Unmarshal(payload, &tagged); err != nil {
					return err
				}
				tagged["goal"], err = json.Marshal(w.state.ID)
				if err != nil {
					return err
				}
				payload, err = json.Marshal(tagged)
				if err != nil {
					return err
				}
			}
			entry := session.Entry{
				// The entry carries the id the stream used, so a transcript read
				// after the turn returns the row the client already built.
				ID:      entryID,
				Type:    "message",
				Data:    payload,
				Created: time.Now().UnixMilli(),
			}
			var usage int64
			if assistant && w.state != nil {
				usage = int64(a.Usage.Input) + int64(a.Usage.Output)
			}
			if usage > 0 {
				err = d.appendGoalWork(db, sessionID, entry, w.state.ID, usage)
			} else {
				err = session.Append(db, sessionID, entry)
			}
			if err != nil {
				appendErrors = append(appendErrors, err)
				return nil
			}
			if assistant {
				turn.appended = true
			}

			contract.PublishTypedEvent("message.updated", map[string]any{
				"sessionID": sessionID,
				"role":      event.Message.Role(),
			})
			return nil
		}
		return nil
	})

	// The turn gets its own cancellable context, and the agent behind it is
	// published for as long as it runs. That registration is what makes
	// session.interrupt possible: the composer's Stop arrives on a different
	// request, which has no other way to reach this agent.
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	run := d.Runs.begin(sessionID, agent, cancel)
	defer d.Runs.end(sessionID)
	if w.synthetic {
		owned, err := d.ownsGoal(db, sessionID, w.state)
		if err != nil || !owned {
			return err
		}
	}

	if err := db.Model(&model.SessionModel{}).Where("id = ?", sessionID).Update("time_busy", run.started.UnixMilli()).Error; err != nil {
		return err
	}
	contract.PublishTypedEvent("session.execution.started", map[string]any{"sessionID": sessionID})

	runErr := agent.Prompt(runCtx, initial...)

	// pi reports the outcome through the agent's state, not the return value:
	// PromptText swallows the run error and records it on the last message. A
	// Stop and a provider failure therefore look alike there, and only the
	// registry can tell them apart — it is the only place that knows a reader
	// pressed Stop.
	aborted := run.wasAborted()

	if len(appendErrors) > 0 {
		return fmt.Errorf("persist turn: %w", appendErrors[0])
	}
	if !aborted && runErr != nil {
		return runErr
	}
	// The turn closes with a stored idle marker. It is what tells a reader where
	// one turn ends and the next begins, so a turn's duration and token rate are
	// measured from its own prompt instead of drifting back to the first one in
	// the conversation. Idle entries are not replayed into the agent.
	idleOutcome := "succeeded"
	idleFailure := ""
	// A Stop that landed before the provider finished a message leaves the row
	// the client built from session.step.started with nothing behind it. Storing
	// the abort under that same id is what keeps the reader's row — and the
	// knowledge that they stopped it — after a reload.
	if aborted && !turn.appended && turn.id != "" {
		if encoded, encodeErr := piagent.EncodeAgentMessage(piagent.AssistantMessage{
			Content:      piagent.ContentList{},
			StopReason:   piagent.StopAborted,
			ErrorMessage: "Step interrupted",
			Timestamp:    time.Now().UnixMilli(),
		}); encodeErr == nil {
			if err := session.Append(db, sessionID, session.Entry{
				ID:      turn.id,
				Type:    "message",
				Data:    turn.stamped(finishedPayload(encoded, true)),
				Created: time.Now().UnixMilli(),
			}); err != nil {
				appendErrors = append(appendErrors, err)
			}
		}
	}

	switch {
	case aborted:
		// Without its own outcome the client measures the interrupted turn as a
		// successful one, and its duration runs on to the next prompt.
		idleOutcome = "interrupted"
	case agent.State().ErrorMessage != "":
		idleOutcome = "failed"
		idleFailure = agent.State().ErrorMessage
	}
	if len(appendErrors) > 0 {
		return appendErrors[0]
	}
	id := newMessageID()
	created := time.Now().UnixMilli()
	var afterSnapshot []byte
	if beforeSnapshot != nil {
		afterSnapshot = d.captureTurn(context.WithoutCancel(ctx), row.Directory)
	}
	if err := db.Transaction(func(tx *gorm.DB) error {
		if err := session.Append(tx, sessionID, session.Entry{ID: id, Type: "idle", Data: idleMarkerData(idleOutcome, idleFailure), Created: created}); err != nil {
			return err
		}
		if afterSnapshot != nil {
			if err := tx.Create(&model.TurnSnapshot{IdleID: id, SessionID: sessionID, Directory: row.Directory, Before: beforeSnapshot, After: afterSnapshot}).Error; err != nil {
				return fmt.Errorf("persist turn snapshot: %w", err)
			}
		}
		return tx.Model(&model.SessionModel{}).Where("id = ?", sessionID).Update("time_idle", created).Error
	}); err != nil {
		return fmt.Errorf("persist idle marker: %w", err)
	}
	data := map[string]any{"sessionID": sessionID}
	if aborted {
		data["reason"] = "user"
	}
	if idleFailure != "" {
		data = failureEvent(sessionID, idleFailure)
	}
	contract.PublishEvent(map[string]any{"type": "session.execution." + idleOutcome, "id": "evt_" + strings.TrimPrefix(id, "msg_"), "created": created, "data": data})
	w.outcome, w.failure = idleOutcome, idleFailure
	return nil
}

// admittedPrompt is the answer to a prompt a running turn took over.
//
// The reader's message is accepted, not answered: the turn it joined produces
// the answer and streams it like any other. Returning the admitted item is what
// lets the composer reconcile its optimistic row with the server's.
func admittedPrompt(userID, sessionID string, delivery contract.SessionInboxDelivery, text string, created int64) *contract.SessionPromptResponse {
	out := &contract.SessionPromptResponse{}
	out.Body.Data = contract.SessionInboxUser{
		ID:        contract.SessionMessageID(userID),
		Type:      "user",
		SessionID: contract.SessionID(sessionID),
		Delivery:  delivery,
		Payload:   contract.SessionInboxUserPayload{Text: text},
		Time:      contract.SessionInboxUserTime{Created: float64(created)},
	}
	return out
}

// pickProviderModel chooses the provider row and model a turn runs on.
//
// The order is the session's own choice, then the row's default model, then the
// first model the user kept. It fails loudly rather than guessing a model the
// provider may not serve.
func pickProviderModel(rows []model.ProviderModel, sessionModel string) (model.ProviderModel, string, error) {
	// The contract stores the model as {id, providerID}; the composer talks about
	// a modelID. Both spellings are accepted so a row written by either works.
	var selected struct {
		ProviderID string `json:"providerID"`
		ModelID    string `json:"modelID"`
		ID         string `json:"id"`
	}
	if strings.TrimSpace(sessionModel) != "" {
		_ = json.Unmarshal([]byte(sessionModel), &selected)
	}

	for _, row := range rows {
		if !row.Enabled {
			continue
		}
		if selected.ProviderID != "" && row.ID != selected.ProviderID {
			continue
		}

		modelID := selected.ModelID
		if modelID == "" {
			modelID = selected.ID
		}
		// The picker and the stored row may spell the model as
		// "providerID/modelID"; the provider wants the bare name.
		modelID = strings.TrimPrefix(modelID, row.ID+"/")
		if modelID == "" {
			modelID = row.DefaultModel
		}
		if modelID == "" {
			if kept := provider.KeptModels(row); len(kept) > 0 {
				modelID = kept[0].ID
			}
		}
		if modelID == "" {
			continue
		}
		return row, modelID, nil
	}

	return model.ProviderModel{}, "", errors.New("no model available: add a provider and pick a model in settings")
}

// newMessageID mints the id of one stored message.
//
// The transcript's schema keys on the msg_ prefix, and the entry store's own ids
// are generic, so the prompt assigns the message id itself.
func newMessageID() string {
	buf := make([]byte, 8)
	if _, err := rand.Read(buf); err != nil {
		return fmt.Sprintf("msg_%d", time.Now().UnixNano())
	}
	return "msg_" + hex.EncodeToString(buf)
}

// structuredFailure is how a failed turn travels in the contract's error slot.
//
// The event and the stored idle marker both declare a Session.StructuredError,
// and the transcript reads the failure text off `error.message`. A bare string in
// that slot decodes to no message at all, which is why the turn's Error row came
// out empty and a provider failure looked like a turn that did nothing.
func structuredFailure(message string) contract.SessionStructuredError {
	return contract.SessionStructuredError{
		Type:    "session.execution",
		Message: message,
	}
}

// failureEvent is the payload of session.execution.failed for one turn.
func failureEvent(sessionID, message string) map[string]any {
	return map[string]any{
		"sessionID": sessionID,
		"error":     structuredFailure(message),
	}
}

// idleMarkerData is the stored shape of the marker that closes a turn.
//
// The outcome decides whether the turn is measured as finished, interrupted or
// failed, and a failure carries its reason as the contract's structured error so
// the transcript can draw it after a reload.
func idleMarkerData(outcome, failure string) map[string]any {
	data := map[string]any{"outcome": outcome}
	if failure != "" {
		data["error"] = structuredFailure(failure)
	}
	return data
}

// permissionForTool names the action a call takes, the resources it touches, and
// what an "always" answer would cover.
//
// The split follows the reference UI: the file-changing tools share one action,
// so one approval covers a write, an edit and a patch alike; a shell call is
// judged per command it would run; and a path that leaves the working directory
// is judged as reaching outside it.
func permissionForTool(name string, args json.RawMessage, cwd string) (string, []string, []string) {
	var fields map[string]any
	if len(args) > 0 {
		_ = json.Unmarshal(args, &fields)
	}

	switch name {
	case "read", "glob", "grep", "list", "skill", "webfetch":
		return "read", []string{"*"}, []string{"*"}

	case "write", "edit", "apply_patch", "mkdir", "touch", "rm", "rmdir", "mv":
		paths := changedPaths(fields)
		if outside := outsidePaths(paths, cwd); len(outside) > 0 {
			return "external_directory", outside, []string{"*"}
		}
		return "edit", paths, []string{"*"}

	case "shell":
		commands := splitCommands(textField(fields, "command"))
		if len(commands) == 0 {
			return "shell", []string{"*"}, []string{"*"}
		}
		saves := make([]string, 0, len(commands))
		for _, command := range commands {
			saves = append(saves, commandPrefix(command))
		}
		return "shell", commands, saves
	}

	return name, []string{"*"}, []string{"*"}
}

// changedPaths reads the paths a file tool would touch.
func changedPaths(fields map[string]any) []string {
	paths := make([]string, 0, 2)
	for _, key := range []string{"path", "src", "dst"} {
		if value := textField(fields, key); value != "" {
			paths = append(paths, value)
		}
	}
	if len(paths) == 0 {
		return []string{"*"}
	}

	return paths
}

// outsidePaths returns the paths that leave the working directory.
func outsidePaths(paths []string, cwd string) []string {
	if strings.TrimSpace(cwd) == "" {
		return nil
	}

	outside := make([]string, 0, len(paths))
	for _, path := range paths {
		if path == "*" {
			continue
		}
		if escapesDirectory(path, cwd) {
			outside = append(outside, path)
		}
	}

	return outside
}

// escapesDirectory reports whether a path, read from cwd, leaves it.
func escapesDirectory(path, cwd string) bool {
	resolved := path
	if !filepath.IsAbs(resolved) {
		resolved = filepath.Join(cwd, resolved)
	}

	rel, err := filepath.Rel(cwd, resolved)
	if err != nil {
		return true
	}

	return rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// textField reads one string argument.
func textField(fields map[string]any, key string) string {
	value, ok := fields[key].(string)
	if !ok {
		return ""
	}

	return strings.TrimSpace(value)
}

// splitCommands breaks a command line at its separators, leaving the ones inside
// quotes alone.
func splitCommands(command string) []string {
	segments := make([]string, 0, 2)

	var current strings.Builder
	var quote rune

	flush := func() {
		if trimmed := strings.TrimSpace(current.String()); trimmed != "" {
			segments = append(segments, trimmed)
		}
		current.Reset()
	}

	runes := []rune(command)
	for index := 0; index < len(runes); index++ {
		char := runes[index]

		if quote != 0 {
			current.WriteRune(char)
			if char == quote {
				quote = 0
			}
			continue
		}
		if char == '\'' || char == '"' {
			quote = char
			current.WriteRune(char)
			continue
		}

		rest := string(runes[index:])
		if strings.HasPrefix(rest, "&&") || strings.HasPrefix(rest, "||") {
			flush()
			index++
			continue
		}
		if char == ';' || char == '|' || char == '\n' {
			flush()
			continue
		}

		current.WriteRune(char)
	}
	flush()

	return segments
}

// commandPrefix is the pattern an approval would record. The second word is kept
// when it names a subcommand, so approving `go test` does not approve `go run`.
func commandPrefix(command string) string {
	fields := strings.Fields(command)
	if len(fields) == 0 {
		return "*"
	}
	if len(fields) >= 2 {
		second := fields[1]
		if !strings.HasPrefix(second, "-") && !strings.ContainsAny(second, "/.=$<>") {
			return fields[0] + " " + second
		}
	}

	return fields[0]
}
