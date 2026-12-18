package llm

// The acp provider: a local Agent Client Protocol agent (claude-agent-acp,
// codex-acp, opencode acp, coddy acp, ...) served as a model. The agent is a
// whole agent: it brings its own instructions and tools and runs them in the
// session's workspace; Coddy sees a model that answers with text and never
// calls a Coddy tool. Design: docs/plans/acp-provider.md.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"auth/internal/host/config"

	acpsdk "github.com/coder/acp-go-sdk"
)

const (
	// acpDefaultModel keeps the agent's own model.
	acpDefaultModel = "default"
	// acpCloseTimeout bounds closing a session.
	acpCloseTimeout = 5 * time.Second
	// acpEmptyAnswer is the answer of a prompt that completed with no text.
	// Without it the loop would take the step for an empty answer and send
	// the agent the same prompt again.
	acpEmptyAnswer = "(the agent finished without a message)"
)

// Bounds of a prompt, variables so the tests can shorten them.
var (
	// acpCancelWait is how long a cancelled prompt waits for the agent to
	// confirm the cancellation before the prompt is abandoned.
	acpCancelWait = 10 * time.Second
	// acpAbandonWait is how long an abandoned prompt may still take to end
	// before its agent process is killed; the conversation stays locked
	// until then, so no retry runs next to it.
	acpAbandonWait = 20 * time.Second
	// acpSilence is how long a prompt may send nothing (time waiting on a
	// person not counted) before it is taken for stuck.
	acpSilence = 30 * time.Minute
)

type acpProvider struct {
	in ProviderInput
}

func newACPProvider(in ProviderInput) *acpProvider { return &acpProvider{in: in} }

// Complete runs the prompt and returns the whole answer.
func (p *acpProvider) Complete(ctx context.Context, messages []Message, tools []ToolDefinition) (*Response, error) {
	return p.Stream(ctx, messages, tools, nil)
}

// Stream sends the agent what its session does not hold yet and streams the
// answer. tools is ignored: the agent has its own.
func (p *acpProvider) Stream(ctx context.Context, messages []Message, _ []ToolDefinition, onChunk func(StreamChunk)) (*Response, error) {
	conv := ConversationFrom(ctx)
	if err := p.admit(conv); err != nil {
		return nil, err
	}
	spec, err := resolveACPSpec(p.in, conv.SessionID, conv.CWD)
	if err != nil {
		return nil, err
	}
	if p.in.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, p.in.Timeout)
		defer cancel()
	}
	sessionCWD := spec.sessionCWD
	if strings.TrimSpace(conv.CWD) != "" && strings.TrimSpace(p.in.ACP.CWD) == "" {
		sessionCWD = conv.CWD
	}
	if abs, err := filepath.Abs(sessionCWD); err == nil {
		sessionCWD = abs
	}
	history, ephemeral := acpHistory(messages)

	convKey := conv.SessionID + "\x00" + sessionCWD
	entry, release, c, err := p.lockConversation(ctx, spec, convKey)
	if err != nil {
		return nil, err
	}
	defer release()
	proc := entry.proc
	unlock := true
	defer func() {
		if unlock {
			c.lastUsed = time.Now()
			c.unlock()
		}
	}()

	// A prompt whose outcome is unknown and whose session is gone with it (an
	// abandoned prompt, a process that died after the agent acted) is still
	// never sent again, though no binding remembers it.
	lostKey := spec.name + "\x00" + convKey
	if c.sessionID == "" && acpAgents.lostUncertain(lostKey, history) {
		return nil, &ACPError{Kind: ACPErrorStalled, Agent: spec.label(), Message: "the agent's last prompt in this conversation ended without a clear outcome and may have run; it is not sent again. Send a new message to go on"}
	}

	plan, ok, err := c.planPrompt(history)
	if err != nil {
		return nil, err
	}
	if ok && !proc.hasSession(c.sessionID) {
		ok = false
	}
	sessionID := c.sessionID
	if ok {
		if err := p.applySelection(ctx, proc, sessionID, conv); err != nil {
			var acpErr *ACPError
			if !errors.As(err, &acpErr) || (acpErr.Kind != ACPErrorSelect && acpErr.Kind != ACPErrorRPC) {
				// A cancellation or a dead agent is not the session's fault.
				return nil, err
			}
			// A session that cannot be brought back to the wanted state is
			// replaced by a new one.
			proc.log.DebugContext(ctx, "acp session left for a new one", "agent", spec.label(), "error", err)
			ok = false
		}
	}
	if !ok {
		sessionID, plan, err = p.openACPSession(ctx, proc, spec, c, sessionCWD, history, conv)
		if err != nil {
			return nil, err
		}
	}
	c.sessionID = sessionID
	proc.clientFS.registerSession(sessionID, sessionCWD, conv.AdditionalDirectories)
	if conv.OnDetachedEvent != nil {
		p.installDetachedHandler(proc, sessionID, conv)
	}

	blocks := acpPromptBlocks(plan, ephemeral, proc.caps.image, proc.caps.embeddedContext)
	out := p.runPrompt(ctx, proc, sessionID, blocks, conv, onChunk)
	if len(out.steered) > 0 {
		plan.send = append(append([]Message(nil), plan.send...), out.steered...)
	}
	switch {
	case out.err == nil:
		c.commit(plan, true)
		acpAgents.clearUncertain(lostKey)
		if conv.OnSessionBound != nil && sessionID != "" {
			lastDigest := ""
			if len(out.steered) > 0 {
				lastDigest = acpMessageDigest(out.steered[len(out.steered)-1])
			} else if len(history) > 0 {
				lastDigest = acpMessageDigest(history[len(history)-1])
			}
			conv.OnSessionBound(sessionID, lastDigest)
		}
	case out.abandoned:
		// The agent did not confirm the cancellation: the session is given
		// up, and the conversation stays locked until the prompt ends or
		// its process is killed.
		proc.closeSession(sessionID)
		c.reset()
		acpAgents.markUncertain(lostKey, history)
		unlock = false
		go func() {
			defer func() {
				c.lastUsed = time.Now()
				c.unlock()
			}()
			select {
			case <-out.response:
			case <-proc.done:
			case <-time.After(acpAbandonWait):
				proc.log.WarnContext(ctx, "acp agent did not end a cancelled prompt; stopping it", "agent", spec.label(), "provider", spec.name)
				acpAgents.kill(entry)
			}
		}()
	case out.updated:
		// The agent reported something before the prompt failed: it may
		// have acted on the message. It is recorded, never sent again.
		if errors.Is(out.err, context.Canceled) {
			// The person stopped it: the answer so far is the agent's own.
			c.commitStopped(plan)
		} else {
			c.commit(plan, false)
		}
		// The binding may go later (a sweep, an idle stop, a crash): the pool
		// remembers.
		acpAgents.markUncertain(lostKey, history)
	default:
		// Refused before the agent did anything: a new session starts next
		// time.
		proc.closeSession(sessionID)
		c.reset()
	}
	return out.resp, out.err
}

func (p *acpProvider) openACPSession(
	ctx context.Context,
	proc *acpProcess,
	spec acpSpec,
	c *acpConversation,
	sessionCWD string,
	history []Message,
	conv *Conversation,
) (string, acpPromptPlan, error) {
	if c.sessionID != "" {
		proc.closeSession(c.sessionID)
	}
	c.reset()
	if conv.MCPBridge != nil && proc.mcpBridge != nil {
		proc.mcpBridge.register(conv.MCPBridge)
	}
	if sessionID, plan, ok := p.tryResumeACPSession(ctx, proc, spec, c, sessionCWD, history, conv); ok {
		return sessionID, plan, nil
	}
	if sessionID, plan, ok := p.tryForkACPSession(ctx, proc, spec, c, sessionCWD, history, conv); ok {
		return sessionID, plan, nil
	}
	sessionID, err := proc.newSession(ctx, sessionCWD, conv)
	if err != nil {
		return "", acpPromptPlan{}, err
	}
	plan := acpPromptPlan{send: history, fresh: true}
	if err := p.applySelection(ctx, proc, sessionID, conv); err != nil {
		proc.closeSession(sessionID)
		return "", acpPromptPlan{}, err
	}
	return sessionID, plan, nil
}

// tryResumeACPSession tries resuming a persisted or externally attached ACP
// session when the agent advertises session/resume or loadSession and history aligns.
func (p *acpProvider) tryResumeACPSession(
	ctx context.Context,
	proc *acpProcess,
	spec acpSpec,
	c *acpConversation,
	sessionCWD string,
	history []Message,
	conv *Conversation,
) (string, acpPromptPlan, bool) {
	if conv.ResumeSessionID == "" || (conv.ResumeAfterDigest == "" && !conv.ResumeExternal) {
		return "", acpPromptPlan{}, false
	}
	delta, prefix, aligned := acpResumeDelta(history, conv.ResumeAfterDigest)
	if conv.ResumeExternal && conv.ResumeAfterDigest == "" {
		delta, prefix, aligned = history, nil, true
	}
	if !aligned {
		return "", acpPromptPlan{}, false
	}
	resumedID, err := proc.resumeSession(ctx, conv.ResumeSessionID, sessionCWD, conv)
	if err != nil {
		proc.log.DebugContext(ctx, "acp session resume fell back to new session", "agent", spec.label(), "session", conv.ResumeSessionID, "error", err)
		return "", acpPromptPlan{}, false
	}
	if resumedID == "" {
		return "", acpPromptPlan{}, false
	}
	c.record = prefix
	if err := p.applySelection(ctx, proc, resumedID, conv); err != nil {
		proc.closeSession(resumedID)
		c.reset()
		return "", acpPromptPlan{}, false
	}
	return resumedID, acpPromptPlan{send: delta, fresh: false}, true
}

// tryForkACPSession tries native session/fork when branching from a
// parent/checkpoint ACP session and the agent advertises sessionCapabilities.fork.
func (p *acpProvider) tryForkACPSession(
	ctx context.Context,
	proc *acpProcess,
	spec acpSpec,
	c *acpConversation,
	sessionCWD string,
	history []Message,
	conv *Conversation,
) (string, acpPromptPlan, bool) {
	if conv.ForkFromSessionID == "" || !proc.caps.fork {
		return "", acpPromptPlan{}, false
	}
	delta, prefix, aligned := acpResumeDelta(history, conv.ForkAfterDigest)
	if conv.ForkAfterDigest == "" {
		delta, prefix, aligned = history, nil, true
	}
	if !aligned {
		return "", acpPromptPlan{}, false
	}
	forkedID, err := proc.forkSession(ctx, conv.ForkFromSessionID, sessionCWD, conv)
	if err != nil {
		proc.log.DebugContext(ctx, "acp session fork fell back to new session", "agent", spec.label(), "source", conv.ForkFromSessionID, "error", err)
		return "", acpPromptPlan{}, false
	}
	if forkedID == "" {
		return "", acpPromptPlan{}, false
	}
	c.record = prefix
	if err := p.applySelection(ctx, proc, forkedID, conv); err != nil {
		proc.closeSession(forkedID)
		c.reset()
		return "", acpPromptPlan{}, false
	}
	return forkedID, acpPromptPlan{send: delta, fresh: false}, true
}

// lockConversation acquires the agent of spec and the conversation key of
// it. A call that waited for the conversation may find the agent gone - the
// watcher of an abandoned prompt killed it - and then takes the new one.
func (p *acpProvider) lockConversation(ctx context.Context, spec acpSpec, key string) (*acpPoolEntry, func(), *acpConversation, error) {
	for {
		entry, release, err := acpAgents.acquire(ctx, spec)
		if err != nil {
			return nil, nil, nil, err
		}
		c := entry.conversation(key)
		if err := c.lock(ctx); err != nil {
			release()
			return nil, nil, nil, err
		}
		entry.convMu.Lock()
		current := entry.conversations[key] == c
		entry.convMu.Unlock()
		if !current {
			// A sweep released the binding between the lookup and the lock.
			c.unlock()
			release()
			continue
		}
		if entry.proc.alive() {
			return entry, release, c, nil
		}
		c.unlock()
		release()
		select {
		case <-entry.proc.done:
		case <-ctx.Done():
			return nil, nil, nil, ctx.Err()
		}
	}
}

// admit refuses the calls an acp model does not serve.
func (p *acpProvider) admit(conv *Conversation) error {
	if p.in.ACP == nil {
		return &ACPError{Kind: ACPErrorConfig, Agent: p.in.Name, Message: "acp.command is not set"}
	}
	if conv == nil || conv.SessionID == "" {
		return &ACPError{Kind: ACPErrorUnsupported, Agent: p.in.Name, Message: "an acp model answers inside a session only; this call (compaction, a title, the goal check, a direct completion) needs a model of another type"}
	}
	if conv.Restricted {
		return &ACPError{Kind: ACPErrorUnsupported, Agent: p.in.Name, Message: "an acp model is not available on a restricted turn: its agent's own tools are not held by the restriction"}
	}
	if conv.Mode == "plan" || conv.Mode == "ask" {
		if p.in.ACP.Modes.For(conv.Mode) == "" {
			return &ACPError{Kind: ACPErrorConfig, Agent: p.in.Name, Message: fmt.Sprintf("acp.modes.%s of provider %q is not set: in %s mode the agent would run in its own default mode, which may write without asking. Set it to a read-only mode of the agent (claude-agent-acp: plan, codex-acp: read-only, opencode: plan, coddy: ask, zcode: plan)", conv.Mode, p.in.Name, conv.Mode)}
		}
	}
	return nil
}

// acpPromptOutcome is how one prompt ended.
type acpPromptOutcome struct {
	resp *Response
	err  error
	// updated: the agent reported anything for the prompt.
	updated bool
	// abandoned: the prompt did not end when cancelled; response yields its
	// answer if it ever comes.
	abandoned bool
	response  <-chan acpMessage
	// steered holds any mid-turn user messages delivered via native prompt
	// steering so the conversation record stays aligned.
	steered []Message
}

// runPrompt sends one session/prompt and turns what the agent reports into
// chunks until the prompt's response arrives.
func (p *acpProvider) runPrompt(ctx context.Context, proc *acpProcess, sessionID string, blocks []acpContentBlock, conv *Conversation, onChunk func(StreamChunk)) acpPromptOutcome {
	sink := newACPSink()
	detach := proc.attach(sessionID, sink)
	defer func() {
		detach()
		// A permission request queued behind the prompt's response is still
		// owed an answer: the protocol wants cancelled.
		for _, ev := range sink.drain() {
			if ev.permission != nil {
				answer(ev.reply, acpPermissionOutcome{Outcome: "cancelled"})
			}
			if ev.elicitation != nil {
				answerElicitation(ev.elicitReply, acpElicitationOutcome{Action: "cancel"})
			}
		}
	}()
	respCh, err := proc.startPrompt(ctx, acpsdk.PromptRequest{SessionId: acpsdk.SessionId(sessionID), Prompt: acpSDKBlocks(blocks)})
	if err != nil {
		// The line may have gone out before the write failed: what the agent
		// already reported for the prompt says whether it acted on it.
		updated := false
		for _, ev := range sink.drain() {
			if ev.actedOn() {
				updated = true
			}
			if ev.permission != nil {
				answer(ev.reply, acpPermissionOutcome{Outcome: "cancelled"})
			}
			if ev.elicitation != nil {
				answerElicitation(ev.elicitReply, acpElicitationOutcome{Action: "cancel"})
			}
		}
		return acpPromptOutcome{err: withUpdated(err, updated), updated: updated}
	}

	st := newACPStreamState(onChunk)
	st.cwd = conv.CWD
	st.proc = proc
	st.sessionID = sessionID
	st.onTitle = conv.OnTitle
	st.onContextUsage = conv.OnContextUsage
	st.onModeChanged = conv.OnModeChanged
	st.onNotice = conv.OnNotice
	st.onSubagent = conv.OnSubagent
	st.onStateChange = conv.OnStateChange
	perms := newACPPermissions(proc)
	defer perms.cancelAll()
	elicits := newACPElicitations(proc)
	defer elicits.cancelAll()
	handle := func(events []acpEvent) {
		for _, ev := range events {
			if ev.actedOn() {
				st.updated = true
			}
			switch {
			case ev.update != nil:
				st.update(*ev.update)
			case ev.permission != nil:
				req := st.mergedPermission(*ev.permission)
				perms.handle(ctx, ev.reply, func(pctx context.Context) acpPermissionOutcome {
					return p.decidePermission(pctx, proc, conv, req)
				})
			case ev.elicitation != nil:
				req := *ev.elicitation
				elicits.handle(ctx, ev.elicitReply, func(ectx context.Context) acpElicitationOutcome {
					return p.decideElicitation(ectx, conv, req)
				})
			}
		}
	}
	type acpSteerResult struct {
		msg acpMessage
		ok  bool
	}
	var steered []Message
	var steerPending int
	steerDone := make(chan acpSteerResult, 4)
	steerStop := make(chan struct{})
	defer close(steerStop)
	primaryCh := respCh
	lastRespCh := respCh
	var steerWake <-chan struct{}
	if conv != nil && conv.SteerWake != nil && conv.ClaimSteer != nil && proc.supportsPromptSteering() {
		steerWake = conv.SteerWake
	}
	trySteer := func() {
		if conv == nil || conv.ClaimSteer == nil {
			return
		}
		msgs, serr := conv.ClaimSteer()
		if serr != nil || len(msgs) == 0 {
			return
		}
		steerBlocks := acpPromptBlocks(acpPromptPlan{send: msgs}, nil, proc.caps.image, proc.caps.embeddedContext)
		sch, startErr := proc.startPrompt(ctx, acpsdk.PromptRequest{
			SessionId: acpsdk.SessionId(sessionID),
			Prompt:    acpSDKBlocks(steerBlocks),
		})
		if startErr != nil {
			proc.log.WarnContext(ctx, "acp native steer prompt failed", "agent", proc.spec.label(), "error", startErr)
			return
		}
		steered = append(steered, msgs...)
		steerPending++
		lastRespCh = sch
		go func() {
			m, ok := <-sch
			select {
			case steerDone <- acpSteerResult{msg: m, ok: ok}:
			case <-steerStop:
			}
		}()
	}
	fail := func(err error) acpPromptOutcome {
		return acpPromptOutcome{resp: st.partial(), err: withUpdated(err, st.updated), updated: st.updated, steered: steered}
	}
	finishPrompt := func(m acpMessage, ok bool) acpPromptOutcome {
		if !ok {
			return fail(proc.exitError())
		}
		if m.Error != nil {
			return fail(proc.rpcError("session/prompt", m.Error))
		}
		var res acpsdk.PromptResponse
		_ = json.Unmarshal(m.Result, &res)
		if res.StopReason == acpsdk.StopReasonCancelled {
			if err := ctx.Err(); err != nil {
				return fail(err)
			}
			return fail(&ACPError{Kind: ACPErrorCancelled, Agent: proc.spec.label()})
		}
		if checkErr := proc.checkPromptOutcome(ctx, sessionID, string(res.StopReason)); checkErr != nil {
			return fail(checkErr)
		}
		return acpPromptOutcome{resp: st.finish(res), updated: st.updated, steered: steered}
	}

	silence := time.NewTimer(acpSilence)
	defer silence.Stop()
	quiet := func() {
		if !silence.Stop() {
			select {
			case <-silence.C:
			default:
			}
		}
		silence.Reset(acpSilence)
	}
	var cancelErr error
	for cancelErr == nil {
		select {
		case m, ok := <-primaryCh:
			// Everything the agent sent before its response is queued by now:
			// the reader routes in order.
			handle(sink.drain())
			primaryCh = nil
			if !ok {
				return fail(proc.exitError())
			}
			if steerPending > 0 {
				// Native steering sent a follow-up session/prompt that is still
				// running (e.g. agy settles the earlier prompt immediately and
				// continues the turn under the steered prompt). Stay attached
				// until every in-flight prompt for this turn settles.
				if m.Error != nil {
					proc.log.WarnContext(ctx, "acp primary prompt returned error while steered prompt active", "agent", proc.spec.label(), "error", proc.rpcError("session/prompt", m.Error))
				}
				st.textBroken = true
				quiet()
				continue
			}
			return finishPrompt(m, ok)
		case <-steerWake:
			trySteer()
			quiet()
		case sr := <-steerDone:
			handle(sink.drain())
			if steerPending > 0 {
				steerPending--
			}
			if primaryCh == nil && steerPending == 0 {
				return finishPrompt(sr.msg, sr.ok)
			}
			if !sr.ok {
				return fail(proc.exitError())
			}
			if sr.msg.Error != nil {
				proc.log.WarnContext(ctx, "acp steered prompt returned error while another prompt active", "agent", proc.spec.label(), "error", proc.rpcError("session/prompt", sr.msg.Error))
			}
			st.textBroken = true
			quiet()
		case <-sink.signal:
			handle(sink.drain())
			quiet()
		case <-perms.settled:
			// A person answered: the silence bound starts over.
			quiet()
		case <-elicits.settled:
			// A person answered an elicitation form: reset silence bound.
			quiet()
		case <-proc.done:
			handle(sink.drain())
			// The agent answered and then exited: the answer stands.
			answeredThenExited := func(m acpMessage) acpPromptOutcome {
				if m.Error != nil {
					return fail(proc.rpcError("session/prompt", m.Error))
				}
				var res acpsdk.PromptResponse
				_ = json.Unmarshal(m.Result, &res)
				if res.StopReason == acpsdk.StopReasonCancelled {
					return fail(&ACPError{Kind: ACPErrorCancelled, Agent: proc.spec.label()})
				}
				return acpPromptOutcome{resp: st.finish(res), updated: st.updated, steered: steered}
			}
			// The router read every line of the agent's before the
			// connection ended: an answer it kept stands at once, whether
			// or not startPrompt's goroutine is through the SDK yet (on a
			// loaded machine it may not be for a while).
			if m, ok := proc.keptAnswer(sessionID); ok {
				return answeredThenExited(m)
			}
			// Else startPrompt's goroutine has its outcome, or is about to:
			// the SDK's answer, else a closed channel. It is waited for,
			// bounded in case the SDK never lets go.
			wait := time.NewTimer(acpTermGrace)
			defer wait.Stop()
			select {
			case m, ok := <-primaryCh:
				if ok {
					return answeredThenExited(m)
				}
			case sr := <-steerDone:
				if sr.ok {
					return answeredThenExited(sr.msg)
				}
			case <-wait.C:
			}
			return fail(proc.exitError())
		case <-silence.C:
			if perms.waiting() || elicits.waiting() {
				quiet()
				continue
			}
			cancelErr = &ACPError{Kind: ACPErrorStalled, Agent: proc.spec.label(), Message: fmt.Sprintf("the agent sent nothing for %s", acpSilence)}
		case <-ctx.Done():
			cancelErr = ctx.Err()
		}
	}

	// The protocol's cancellation: session/cancel, every pending permission
	// and elicitation request answered cancelled, then the agent's cancelled
	// response, waited for a bounded time.
	proc.notify("session/cancel", acpsdk.CancelNotification{SessionId: acpsdk.SessionId(sessionID)})
	perms.cancelAll()
	elicits.cancelAll()
	deadline := time.NewTimer(acpCancelWait)
	defer deadline.Stop()
	// A write hanging for longer than the grace - the cancellation itself, a
	// permission answer - means the agent does not read its input, and
	// waiting out the cancellation would wait on nothing. Checked until the
	// prompt ends.
	stuck := time.NewTimer(acpWriteGrace / 4)
	defer stuck.Stop()
	// Late updates are not shown, the caller stopped reading, but what they
	// say about the prompt counts.
	settle := func() {
		for _, ev := range sink.drain() {
			if ev.actedOn() {
				st.updated = true
			}
			if ev.permission != nil {
				answer(ev.reply, acpPermissionOutcome{Outcome: "cancelled"})
			}
			if ev.elicitation != nil {
				answerElicitation(ev.elicitReply, acpElicitationOutcome{Action: "cancel"})
			}
		}
	}
	for primaryCh != nil || steerPending > 0 {
		select {
		case <-primaryCh:
			primaryCh = nil
			settle()
		case <-steerDone:
			if steerPending > 0 {
				steerPending--
			}
			settle()
		case <-sink.signal:
			settle()
		case <-proc.done:
			settle()
			return fail(cancelErr)
		case <-stuck.C:
			if proc.writeStuck(acpWriteGrace) {
				proc.log.WarnContext(ctx, "acp agent does not read its input; stopping it", "agent", proc.spec.label())
				go proc.stop()
				settle()
				return fail(cancelErr)
			}
			stuck.Reset(acpWriteGrace / 4)
		case <-deadline.C:
			settle()
			out := fail(cancelErr)
			out.abandoned = true
			out.response = lastRespCh
			return out
		}
	}
	return fail(cancelErr)
}

// installDetachedHandler attaches a persistent session-level handler that
// forwards post-settle notifications and detached permission/elicitation
// requests emitted by the ACP agent after session/prompt returns.
func (p *acpProvider) installDetachedHandler(proc *acpProcess, sessionID string, conv *Conversation) {
	onDetached := conv.OnDetachedEvent
	convCopy := *conv
	st := newACPStreamState(func(chunk StreamChunk) {
		if onDetached == nil {
			return
		}
		ev := ACPDetachedEvent{SessionID: convCopy.SessionID}
		if chunk.TextDelta != "" {
			ev.Text = chunk.TextDelta
		}
		if chunk.ReasoningDelta != "" {
			ev.Reasoning = chunk.ReasoningDelta
		}
		if chunk.AgentTool != nil {
			tc := *chunk.AgentTool
			ev.AgentTool = &tc
		}
		if ev.Text != "" || ev.Reasoning != "" || ev.AgentTool != nil {
			onDetached(ev)
		}
	})
	st.cwd = convCopy.CWD
	st.proc = proc
	st.sessionID = sessionID
	st.onTitle = func(title string) {
		if onDetached != nil {
			onDetached(ACPDetachedEvent{SessionID: convCopy.SessionID, Title: title})
		}
	}
	st.onContextUsage = func(used, size int) {
		if onDetached != nil {
			onDetached(ACPDetachedEvent{SessionID: convCopy.SessionID, UsageUsed: used, UsageSize: size})
		}
	}
	st.onModeChanged = func(modeID string) {
		if onDetached != nil {
			onDetached(ACPDetachedEvent{SessionID: convCopy.SessionID, ModeChanged: modeID})
		}
	}
	st.onNotice = func(notice ACPNotice) {
		if onDetached != nil {
			n := notice
			onDetached(ACPDetachedEvent{SessionID: convCopy.SessionID, Notice: &n})
		}
	}
	st.onSubagent = func(sub ACPSubagentUpdate) {
		if onDetached != nil {
			ev := sub
			onDetached(ACPDetachedEvent{SessionID: convCopy.SessionID, Subagent: &ev})
		}
	}
	st.onStateChange = func(sc ACPStateUpdate) {
		if onDetached != nil {
			ev := sc
			onDetached(ACPDetachedEvent{SessionID: convCopy.SessionID, StateChange: &ev})
		}
	}
	proc.setDetachedHandler(sessionID, func(ev acpEvent) {
		switch {
		case ev.update != nil:
			st.update(*ev.update)
		case ev.permission != nil:
			req := st.mergedPermission(*ev.permission)
			reply := ev.reply
			go func() {
				outcome := p.decidePermission(context.Background(), proc, &convCopy, req)
				answer(reply, outcome)
			}()
		case ev.elicitation != nil:
			req := *ev.elicitation
			reply := ev.elicitReply
			go func() {
				outcome := p.decideElicitation(context.Background(), &convCopy, req)
				answerElicitation(reply, outcome)
			}()
		}
	})
}

const (
	// acpToolProgressMinGrowth is the minimum byte delta in output text before
	// another in-progress tool_call_update is emitted to surfaces.
	acpToolProgressMinGrowth = 256
	// acpToolProgressCoalesceLimit forces an emission after this many coalesced
	// updates so slow drip output still updates visibly.
	acpToolProgressCoalesceLimit = 8
)

// acpToolState is what the agent reported about one of its tool calls.
type acpToolState struct {
	id        string
	name      string
	n         int
	title     string
	kind      string
	status    string
	content   []json.RawMessage
	rawInput  json.RawMessage
	rawOutput json.RawMessage
	locations []acpToolLocation
	meta      map[string]any
	// shown is the title the surfaces know the call by, once they were told
	// of it; sent is the call as they last heard of it.
	shown          string
	sent           AgentToolCall
	hasSent        bool
	lastOutputLen  int
	skippedUpdates int
	subagentSent   ACPSubagentUpdate
	hasSubagent    bool
}

type acpV2TerminalState struct {
	id         string
	command    string
	cwd        string
	output     strings.Builder
	exitStatus *acpTerminalExitStatus
}

// acpStreamState gathers the answer of one prompt.
type acpStreamState struct {
	onChunk func(StreamChunk)
	// cwd is the session's workspace: a tool line names a file in it by
	// its path there.
	cwd            string
	proc           *acpProcess
	sessionID      string
	onTitle        func(string)
	onContextUsage func(int, int)
	onModeChanged  func(string)
	onNotice       func(ACPNotice)
	onSubagent     func(ACPSubagentUpdate)
	onStateChange  func(ACPStateUpdate)
	text           strings.Builder
	reasoning      strings.Builder
	tools          map[string]*acpToolState
	terminals      map[string]*acpV2TerminalState
	compactions    map[string]*strings.Builder
	subagents      map[string]*ACPSubagentUpdate
	updated        bool
	// textBroken: the agent did other work (a thought, a tool call) since
	// its last text, so its next text starts a paragraph of its own.
	textBroken bool
	planSeq    int
}

func newACPStreamState(onChunk func(StreamChunk)) *acpStreamState {
	return &acpStreamState{
		onChunk:     onChunk,
		tools:       map[string]*acpToolState{},
		terminals:   map[string]*acpV2TerminalState{},
		compactions: map[string]*strings.Builder{},
		subagents:   map[string]*ACPSubagentUpdate{},
	}
}

func (s *acpStreamState) emit(c StreamChunk) {
	if s.onChunk != nil {
		s.onChunk(c)
	}
}

func (s *acpStreamState) addText(t string) {
	if t == "" {
		return
	}
	if s.textBroken && s.text.Len() > 0 {
		// An agent sends the parts of an answer it interrupted to think or
		// to run a tool as chunks of one message: without a break the last
		// sentence of one part runs into the first of the next.
		t = paragraphBreak(s.text.String(), t) + t
	}
	s.textBroken = false
	s.text.WriteString(t)
	s.emit(StreamChunk{TextDelta: t})
}

// paragraphBreak is what goes between before and next for next to start a
// paragraph of its own in Markdown: nothing when one of them already holds
// the blank line.
func paragraphBreak(before, next string) string {
	switch {
	case strings.HasSuffix(before, "\n\n"), strings.HasPrefix(next, "\n\n"):
		return ""
	case strings.HasSuffix(before, "\n") || strings.HasPrefix(next, "\n"):
		return "\n"
	}
	return "\n\n"
}

func (s *acpStreamState) addReasoning(t string) {
	if t == "" {
		return
	}
	s.textBroken = true
	s.reasoning.WriteString(t)
	s.emit(StreamChunk{ReasoningDelta: t})
}

func (s *acpStreamState) update(u acpSessionUpdate) {
	switch u.SessionUpdate {
	case "agent_message_chunk":
		if acpContentType(u.Content) == "reasoning" {
			// Coddy's own ACP server (coddy acp as the agent) streams its
			// reasoning this way.
			s.addReasoning(acpContentText(u.Content))
			return
		}
		s.addText(acpContentText(u.Content))
	case "agent_message":
		for _, blk := range acpContentBlockArray(u.Content) {
			if acpContentType(blk) == "reasoning" {
				s.addReasoning(acpContentText(blk))
			} else {
				s.addText(acpContentText(blk))
			}
		}
	case "agent_thought_chunk":
		s.addReasoning(acpContentText(u.Content))
	case "agent_thought":
		for _, blk := range acpContentBlockArray(u.Content) {
			s.addReasoning(acpContentText(blk))
		}
	case "tool_call", "tool_call_update":
		s.tool(u)
	case "tool_call_content_chunk":
		s.toolContentChunk(u)
	case "plan", "plan_update":
		s.plan(u.planEntries())
	case "plan_removed":
		// Gracefully ignore plan removal without failing.
	case "session_info_update":
		if title := strings.TrimSpace(u.Title); title != "" && s.onTitle != nil {
			s.onTitle(title)
		}
	case "usage_update":
		if (u.Used > 0 || u.Size > 0) && s.onContextUsage != nil {
			s.onContextUsage(u.Used, u.Size)
		}
	case "current_mode_update":
		if modeID := strings.TrimSpace(u.CurrentModeID); modeID != "" && s.onModeChanged != nil {
			s.onModeChanged(modeID)
		}
	case "notice":
		if s.onNotice != nil && (strings.TrimSpace(u.Title) != "" || strings.TrimSpace(u.Description) != "") {
			sev := strings.ToLower(strings.TrimSpace(u.Severity))
			if sev == "" {
				sev = "info"
			}
			s.onNotice(ACPNotice{
				Severity:    sev,
				Title:       strings.TrimSpace(u.Title),
				Description: strings.TrimSpace(u.Description),
				Kind:        "notice",
			})
		}
	case "compaction_summary_chunk":
		cid := strings.TrimSpace(u.CompactionID)
		if cid == "" {
			cid = "_default"
		}
		if chunk := acpContentText(u.Content); chunk != "" {
			buf := s.compactions[cid]
			if buf == nil {
				buf = &strings.Builder{}
				s.compactions[cid] = buf
			}
			if buf.Len() < acpToolOutputMax {
				buf.WriteString(chunk)
			}
		}
	case "compaction_update":
		cid := strings.TrimSpace(u.CompactionID)
		if cid == "" {
			cid = "_default"
		}
		status := strings.ToLower(strings.TrimSpace(u.Status))
		desc := acpContentBlocksText(u.Summary)
		if desc == "" {
			if buf := s.compactions[cid]; buf != nil {
				desc = strings.TrimSpace(buf.String())
			}
		}
		if status == "completed" || status == "failed" || status == "error" || status == "cancelled" {
			delete(s.compactions, cid)
		}
		if errStr := acpRawErrorText(u.Error); errStr != "" {
			desc = errStr
		}
		if s.onNotice != nil {
			sev := "info"
			if status == "failed" || status == "error" {
				sev = "error"
			}
			title := "Context compaction"
			if status != "" {
				title = "Context compaction: " + status
			}
			s.onNotice(ACPNotice{
				Severity:    sev,
				Title:       title,
				Description: acpCut(desc, 4096),
				Kind:        "compaction",
			})
		}
	case "state_update":
		state := strings.ToLower(u.stateString())
		if u.Usage != nil && u.Usage.TotalTokens > 0 && s.onContextUsage != nil {
			s.onContextUsage(u.Usage.TotalTokens, 0)
		}
		if state != "" && s.onStateChange != nil {
			s.onStateChange(ACPStateUpdate{
				State:      state,
				StopReason: strings.TrimSpace(u.StopReason),
			})
		}
	case "terminal_update":
		s.terminalUpdate(u)
	case "terminal_output_chunk":
		s.terminalOutputChunk(u)
	case "subagent_update":
		s.subagentUpdate(u)
	case "session_message":
		s.sessionMessageUpdate(u)
	}
}

func (s *acpStreamState) terminalUpdate(u acpSessionUpdate) {
	tid := strings.TrimSpace(u.TerminalID)
	if tid == "" {
		return
	}
	s.textBroken = true
	ts := s.terminals[tid]
	if ts == nil {
		ts = &acpV2TerminalState{id: tid}
		s.terminals[tid] = ts
	}
	if cmd := strings.TrimSpace(u.Command); cmd != "" {
		ts.command = cmd
	}
	if cwd := strings.TrimSpace(u.CWD); cwd != "" {
		ts.cwd = cwd
	}
	if len(u.Output) > 0 && string(u.Output) != "null" {
		if text := acpTerminalUpdateOutputText(u.Output); text != "" {
			ts.output.Reset()
			ts.output.WriteString(acpCutTail(text, acpToolOutputMax))
		}
	}
	if u.ExitStatus != nil {
		ts.exitStatus = u.ExitStatus
	}
	s.emitTerminalTool(ts)
}

func (s *acpStreamState) terminalOutputChunk(u acpSessionUpdate) {
	tid := strings.TrimSpace(u.TerminalID)
	if tid == "" || u.Data == "" {
		return
	}
	s.textBroken = true
	ts := s.terminals[tid]
	if ts == nil {
		ts = &acpV2TerminalState{id: tid}
		s.terminals[tid] = ts
	}
	ts.output.WriteString(u.Data)
	if ts.output.Len() > acpToolOutputMax*2 {
		trimmed := acpCutTail(ts.output.String(), acpToolOutputMax)
		ts.output.Reset()
		ts.output.WriteString(trimmed)
	}
	s.emitTerminalTool(ts)
}

func (s *acpStreamState) emitTerminalTool(ts *acpV2TerminalState) {
	toolID := "term_" + ts.id
	t := s.toolOf(toolID)
	t.name = "terminal"
	t.kind = "execute"
	if ts.command != "" {
		t.title = ts.command
	} else if t.title == "" {
		t.title = "Terminal " + ts.id
	}
	status := "in_progress"
	if ts.exitStatus != nil {
		if (ts.exitStatus.ExitCode != nil && *ts.exitStatus.ExitCode != 0) ||
			(ts.exitStatus.Signal != nil && strings.TrimSpace(*ts.exitStatus.Signal) != "") {
			status = "failed"
		} else {
			status = "completed"
		}
	}
	t.status = status
	inputObj := map[string]any{"command": ts.command}
	if ts.cwd != "" {
		inputObj["workdir"] = ts.cwd
	}
	if rawIn, err := json.Marshal(inputObj); err == nil {
		t.rawInput = rawIn
	}
	if ts.output.Len() > 0 {
		outStr := acpCutTail(ts.output.String(), acpToolOutputMax)
		if rawOut, err := json.Marshal(outStr); err == nil {
			t.rawOutput = rawOut
		}
	}
	s.report(t, acpToolEnded(status))
}

func acpTerminalUpdateOutputText(raw json.RawMessage) string {
	trimmed := trimLeadingSpace(raw)
	if len(trimmed) == 0 || string(trimmed) == "null" {
		return ""
	}
	var s string
	if err := json.Unmarshal(trimmed, &s); err == nil {
		return s
	}
	var obj struct {
		Output string `json:"output"`
		Data   string `json:"data"`
		Text   string `json:"text"`
	}
	if err := json.Unmarshal(trimmed, &obj); err == nil {
		if obj.Output != "" {
			return obj.Output
		}
		if obj.Data != "" {
			return obj.Data
		}
		return obj.Text
	}
	return ""
}

func (s *acpStreamState) subagentUpdate(u acpSessionUpdate) {
	childID := strings.TrimSpace(u.SessionID)
	if childID == "" {
		return
	}
	s.textBroken = true
	ev := s.subagents[childID]
	if ev == nil {
		ev = &ACPSubagentUpdate{
			ChildSessionID:  childID,
			ParentSessionID: s.sessionID,
			Status:          "running",
		}
		s.subagents[childID] = ev
	}
	if title := strings.TrimSpace(u.Title); title != "" {
		ev.Title = title
	} else if desc := strings.TrimSpace(u.Description); desc != "" && ev.Title == "" {
		ev.Title = desc
	}
	if stObj, ok := u.subagentState(); ok && stObj != nil {
		state := strings.ToLower(strings.TrimSpace(stObj.State))
		stopReason := strings.ToLower(strings.TrimSpace(stObj.StopReason))
		errMsg := acpRawErrorText(stObj.Error)
		switch {
		case state == "running" || state == "requires_action":
			ev.Status = "running"
		case stopReason == "error" || errMsg != "":
			ev.Status = "failed"
		case stopReason == "cancelled" || stopReason == "canceled" || state == "unknown":
			ev.Status = "cancelled"
		default:
			ev.Status = "completed"
		}
		if errMsg != "" {
			ev.Result = errMsg
		} else if stopReason != "" && stopReason != "end_turn" && stopReason != "completed" && ev.Result == "" {
			ev.Result = stopReason
		}
	}
	s.emitSubagent(*ev)
}

func (s *acpStreamState) sessionMessageUpdate(u acpSessionUpdate) {
	sender := strings.TrimSpace(u.SenderSessionID)
	recipient := strings.TrimSpace(u.RecipientSessionID)
	childID := recipient
	if childID == "" || childID == s.sessionID {
		return
	}
	prompt := acpContentBlocksText(u.Content)
	if prompt == "" {
		return
	}
	s.textBroken = true
	ev := s.subagents[childID]
	if ev == nil {
		ev = &ACPSubagentUpdate{
			ChildSessionID:  childID,
			ParentSessionID: sender,
			Status:          "running",
		}
		s.subagents[childID] = ev
	}
	if ev.ParentSessionID == "" {
		ev.ParentSessionID = sender
	}
	ev.Prompt = prompt
	s.emitSubagent(*ev)
}

func (s *acpStreamState) emitSubagent(ev ACPSubagentUpdate) {
	if s.onSubagent != nil {
		s.onSubagent(ev)
	}
	// Project standard ACP subagent events as a synthetic "subagent" tool call
	// so they render on the timeline and persist cleanly in session history.
	if ev.ToolCallID != "" {
		// Flavor-extracted subagents already have a real tool call card.
		return
	}
	toolID := "subagent_" + ev.ChildSessionID
	t := s.toolOf(toolID)
	t.name = "subagent"
	t.kind = "agent"
	title := strings.TrimSpace(ev.Title)
	if title == "" {
		title = "Subagent " + ev.ChildSessionID
	}
	t.title = title
	switch ev.Status {
	case "completed":
		t.status = "completed"
	case "failed", "cancelled":
		t.status = "failed"
	default:
		t.status = "in_progress"
	}
	inputObj := map[string]any{
		"childSessionId": ev.ChildSessionID,
		"description":    title,
	}
	if ev.Prompt != "" {
		inputObj["prompt"] = acpCut(ev.Prompt, 4096)
	}
	if ev.Model != "" {
		inputObj["model"] = ev.Model
	}
	if rawIn, err := json.Marshal(inputObj); err == nil {
		t.rawInput = rawIn
	}
	if ev.Result != "" {
		if rawOut, err := json.Marshal(acpCut(ev.Result, acpToolOutputMax)); err == nil {
			t.rawOutput = rawOut
		}
	}
	s.report(t, true)
}

func acpContentBlockArray(raw json.RawMessage) []json.RawMessage {
	trimmed := trimLeadingSpace(raw)
	if len(trimmed) == 0 {
		return nil
	}
	if trimmed[0] == '[' {
		var items []json.RawMessage
		if err := json.Unmarshal(trimmed, &items); err == nil {
			return items
		}
		return nil
	}
	if trimmed[0] == '{' {
		return []json.RawMessage{trimmed}
	}
	return nil
}

func acpContentBlocksText(raw json.RawMessage) string {
	blocks := acpContentBlockArray(raw)
	if len(blocks) == 0 {
		return ""
	}
	var parts []string
	for _, blk := range blocks {
		if t := strings.TrimSpace(acpContentText(blk)); t != "" {
			parts = append(parts, t)
		}
	}
	return strings.Join(parts, "\n")
}

func acpRawErrorText(raw json.RawMessage) string {
	trimmed := trimLeadingSpace(raw)
	if len(trimmed) == 0 || string(trimmed) == "null" {
		return ""
	}
	var s string
	if err := json.Unmarshal(trimmed, &s); err == nil {
		return strings.TrimSpace(s)
	}
	var obj struct {
		Message string `json:"message"`
	}
	if err := json.Unmarshal(trimmed, &obj); err == nil {
		return strings.TrimSpace(obj.Message)
	}
	return ""
}

// plan projects an ACP native plan update into a synthetic "plan" tool call so
// PineCode's native todo pill renders the live checklist.
func (s *acpStreamState) plan(entries []acpPlanEntry) {
	if len(entries) == 0 {
		return
	}
	todos := make([]map[string]string, 0, len(entries))
	for _, entry := range entries {
		content := strings.TrimSpace(entry.Content)
		if content == "" {
			continue
		}
		status := strings.ToLower(strings.TrimSpace(entry.Status))
		switch status {
		case "in_progress", "pending", "completed", "cancelled":
		case "done":
			status = "completed"
		case "failed", "skipped":
			status = "cancelled"
		default:
			status = "pending"
		}
		todos = append(todos, map[string]string{
			"content": content,
			"status":  status,
		})
	}
	if len(todos) == 0 {
		return
	}
	raw, err := json.Marshal(map[string]any{"todos": todos})
	if err != nil {
		return
	}
	s.planSeq++
	call := AgentToolCall{
		ID:     fmt.Sprintf("plan_%d", s.planSeq),
		Title:  "plan",
		Kind:   "plan",
		Status: "completed",
		Input:  string(raw),
	}
	s.emit(StreamChunk{AgentTool: &call})
}

// tool keeps what the agent reports about one of its tool calls and tells
// the surfaces of it (StreamChunk.AgentTool): a call of the agent's own,
// drawn as a tool row, never a tool call of Coddy's that a surface could take
// for one to run.
func (s *acpStreamState) tool(u acpSessionUpdate) {
	s.textBroken = true
	t := s.toolOf(u.ToolCallID)
	if v := strings.TrimSpace(u.Name); v != "" {
		t.name = v
	}
	if v := strings.TrimSpace(u.Title); v != "" {
		t.title = v
	}
	if u.Kind != "" {
		t.kind = u.Kind
	}
	if u.Status != "" {
		t.status = u.Status
	}
	if items := u.toolContent(); len(items) > 0 {
		t.content = items
	}
	if len(u.RawInput) > 0 && string(u.RawInput) != "null" {
		t.rawInput = u.RawInput
	} else if len(t.rawInput) == 0 && len(u.Args) > 0 && string(u.Args) != "null" {
		t.rawInput = u.Args
	}
	if len(u.RawOutput) > 0 && string(u.RawOutput) != "null" {
		t.rawOutput = u.RawOutput
	}
	if len(u.Locations) > 0 {
		t.locations = u.Locations
	}
	if len(u.Meta) > 0 {
		if t.meta == nil {
			t.meta = map[string]any{}
		}
		for k, v := range u.Meta {
			t.meta[k] = v
		}
	}
	if s.proc != nil {
		s.proc.normalizeToolCall(t)
		if sub, ok := s.proc.extractToolSubagent(t); ok {
			if sub.ParentSessionID == "" {
				sub.ParentSessionID = s.sessionID
			}
			if !t.hasSubagent || t.subagentSent != sub {
				t.subagentSent = sub
				t.hasSubagent = true
				if s.onSubagent != nil {
					s.onSubagent(sub)
				}
			}
		}
	}
	s.report(t, false)
}

// toolContentChunk appends incremental ACP v2 tool_call_content_chunk content
// onto an existing tool call and throttles progress emission.
func (s *acpStreamState) toolContentChunk(u acpSessionUpdate) {
	if u.ToolCallID == "" {
		return
	}
	items := u.toolContent()
	if len(items) == 0 {
		return
	}
	s.textBroken = true
	t := s.toolOf(u.ToolCallID)
	t.content = append(t.content, items...)
	s.report(t, false)
}

// toolOf returns the state of the call id, creating it.
func (s *acpStreamState) toolOf(id string) *acpToolState {
	t := s.tools[id]
	if t == nil {
		t = &acpToolState{id: id, n: len(s.tools) + 1}
		s.tools[id] = t
	}
	return t
}

// report tells the surfaces about a call once it says what it works on, or
// ends, or force says so (a permission request about it), and then of every
// change. An agent may announce a call by the tool's bare name with an empty
// input and name what it works on only in a later update (OpenCode: "read",
// then the file): its row waits for that, so it is titled by what it works
// on from the start.
func (s *acpStreamState) report(t *acpToolState, force bool) {
	if t.id == "" {
		return
	}
	if t.shown == "" {
		label, telling := t.label(s.cwd)
		if !telling && !force && !acpToolEnded(t.status) {
			return
		}
		t.shown = label
	}
	var termReader func(string) (string, bool)
	if s.proc != nil && s.proc.clientTerminals != nil {
		sid := s.sessionID
		terms := s.proc.clientTerminals
		termReader = func(termID string) (string, bool) {
			return terms.readSnapshot(sid, termID)
		}
	}
	call := t.callWithTerminals(termReader)
	if agentToolCallEqual(call, t.sent) {
		return
	}
	// Progress emission throttling: always emit first appearance, terminal
	// states, forced reports (permissions), or metadata changes (status/title/
	// kind/input/locations/diffs). Coalesce noisy cumulative output updates
	// while still running so event ingestion and SSE never flood.
	if t.hasSent && !force && !acpToolEnded(call.Status) && agentToolCallOnlyOutputChanged(call, t.sent) {
		delta := len(call.Output) - t.lastOutputLen
		if delta < 0 {
			delta = -delta
		}
		if delta < acpToolProgressMinGrowth && t.skippedUpdates+1 < acpToolProgressCoalesceLimit {
			t.skippedUpdates++
			return
		}
	}
	t.sent = call
	t.hasSent = true
	t.lastOutputLen = len(call.Output)
	t.skippedUpdates = 0
	s.emit(StreamChunk{AgentTool: &call})
}

func agentToolCallOnlyOutputChanged(a, b AgentToolCall) bool {
	if a.ID != b.ID || a.Name != b.Name || a.Title != b.Title || a.Kind != b.Kind || a.Status != b.Status ||
		a.Input != b.Input || len(a.Locations) != len(b.Locations) || len(a.Diffs) != len(b.Diffs) {
		return false
	}
	for i := range a.Locations {
		if a.Locations[i] != b.Locations[i] {
			return false
		}
	}
	for i := range a.Diffs {
		if a.Diffs[i] != b.Diffs[i] {
			return false
		}
	}
	return a.Output != b.Output
}

func agentToolCallEqual(a, b AgentToolCall) bool {
	if a.ID != b.ID || a.Name != b.Name || a.Title != b.Title || a.Kind != b.Kind || a.Status != b.Status ||
		a.Input != b.Input || a.Output != b.Output || a.OutputLines != b.OutputLines || a.TextOffset != b.TextOffset {
		return false
	}
	if len(a.Locations) != len(b.Locations) || len(a.Diffs) != len(b.Diffs) {
		return false
	}
	for i := range a.Locations {
		if a.Locations[i] != b.Locations[i] {
			return false
		}
	}
	for i := range a.Diffs {
		if a.Diffs[i] != b.Diffs[i] {
			return false
		}
	}
	return true
}

func (t *acpToolState) callWithTerminals(termReader func(string) (string, bool)) AgentToolCall {
	status := t.status
	if status == "" {
		status = "pending"
	}
	return AgentToolCall{
		ID:        t.id,
		Name:      t.name,
		Title:     t.shown,
		Kind:      t.kind,
		Status:    status,
		Input:     acpToolInput(t.rawInput),
		Output:    acpToolOutputWithRaw(t.kind, t.content, t.rawOutput, termReader),
		Locations: acpToolLocations(t.locations),
		Diffs:     acpToolDiffs(t.content),
	}
}

func acpToolLocations(locs []acpToolLocation) []string {
	if len(locs) == 0 {
		return nil
	}
	out := make([]string, 0, len(locs))
	seen := make(map[string]struct{}, len(locs))
	for _, loc := range locs {
		p := strings.TrimSpace(loc.Path)
		if p == "" {
			continue
		}
		if _, dup := seen[p]; dup {
			continue
		}
		seen[p] = struct{}{}
		out = append(out, p)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

const acpToolDiffTextMax = 64 << 10

func acpToolDiffs(content []json.RawMessage) []AgentToolDiff {
	if len(content) == 0 {
		return nil
	}
	var out []AgentToolDiff
	for _, raw := range content {
		var item struct {
			Type    string  `json:"type"`
			Path    string  `json:"path"`
			OldText *string `json:"oldText"`
			NewText string  `json:"newText"`
		}
		if err := json.Unmarshal(raw, &item); err != nil || item.Type != "diff" {
			continue
		}
		d := AgentToolDiff{
			Path:    strings.TrimSpace(item.Path),
			NewText: acpCut(item.NewText, acpToolDiffTextMax),
		}
		if item.OldText != nil {
			d.OldText = acpCut(*item.OldText, acpToolDiffTextMax)
		}
		out = append(out, d)
	}
	return out
}

// acpToolEnded reports whether a status is a call's last.
func acpToolEnded(status string) bool {
	return status == "completed" || status == "failed"
}

// endTools ends the calls the agent left open when its prompt completed, in
// the order it announced them: a call it never said more of is shown then.
func (s *acpStreamState) endTools() {
	open := make([]*acpToolState, 0, len(s.tools))
	for _, t := range s.tools {
		if !acpToolEnded(t.status) {
			open = append(open, t)
		}
	}
	sort.Slice(open, func(i, j int) bool { return open[i].n < open[j].n })
	for _, t := range open {
		t.status = "completed"
		s.report(t, true)
	}
}

// acpToolInputMax and acpToolOutputMax bound what a call's row carries of
// its input and output.
const (
	acpToolInputMax      = 32 << 10
	acpToolInputFieldMax = 12 << 10
	acpToolOutputMax     = 64 << 10
)

const acpTailTruncationMarker = "[Earlier output truncated]\n\n"

// acpToolInput is a call's input as the agent reported it, compact JSON;
// empty when it reported none. Large payloads have oversized string fields
// trimmed individually so the resulting JSON remains valid and parseable.
func acpToolInput(raw json.RawMessage) string {
	raw = json.RawMessage(bytes.TrimSpace(raw))
	if len(raw) == 0 || string(raw) == "null" || string(raw) == "{}" {
		return ""
	}
	var b bytes.Buffer
	if err := json.Compact(&b, raw); err != nil {
		return ""
	}
	if b.Len() <= acpToolInputMax {
		return b.String()
	}
	var parsed any
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return acpCut(b.String(), acpToolInputMax)
	}
	for _, fieldLimit := range []int{acpToolInputFieldMax, 4 << 10, 1024, 256} {
		trimmed := acpTrimJSONValue(parsed, fieldLimit)
		if encoded, err := json.Marshal(trimmed); err == nil && len(encoded) <= acpToolInputMax {
			return string(encoded)
		}
	}
	// Last resort: keep only short scalar fields from a top-level object so the
	// JSON remains syntactically valid and key identifiers like Path/CommandLine survive.
	if obj, ok := parsed.(map[string]any); ok {
		minimal := make(map[string]any, len(obj))
		for k, v := range obj {
			switch tv := v.(type) {
			case string:
				minimal[k] = acpCut(tv, 256)
			case float64, bool, nil:
				minimal[k] = tv
			}
		}
		if encoded, err := json.Marshal(minimal); err == nil && len(encoded) <= acpToolInputMax {
			return string(encoded)
		}
	}
	return acpCut(b.String(), acpToolInputMax)
}

func acpTrimJSONValue(v any, fieldLimit int) any {
	switch tv := v.(type) {
	case string:
		return acpCut(tv, fieldLimit)
	case map[string]any:
		out := make(map[string]any, len(tv))
		for k, val := range tv {
			out[k] = acpTrimJSONValue(val, fieldLimit)
		}
		return out
	case []any:
		limit := len(tv)
		if limit > 64 {
			limit = 64
		}
		out := make([]any, limit)
		for i := range limit {
			out[i] = acpTrimJSONValue(tv[i], fieldLimit)
		}
		return out
	default:
		return v
	}
}

func acpToolOutputWithRaw(kind string, content []json.RawMessage, rawOutput json.RawMessage, termReader func(string) (string, bool)) string {
	parts := acpToolContentPartsWithTerminals(content, termReader)
	if len(parts) == 0 && len(rawOutput) > 0 && string(rawOutput) != "null" {
		if extracted := acpRawOutputText(rawOutput); extracted != "" {
			parts = append(parts, extracted)
		}
	}
	joined := strings.Join(parts, "\n\n")
	// Command/execution output keeps the tail so exit codes, stack traces, and
	// error lines at the bottom are preserved instead of truncated away.
	if strings.EqualFold(strings.TrimSpace(kind), "execute") {
		return acpCutTail(joined, acpToolOutputMax)
	}
	return acpCut(joined, acpToolOutputMax)
}

// acpRawOutputText extracts stdout/stderr/output text from rawOutput when
// structured content items were omitted by an agent.
func acpRawOutputText(raw json.RawMessage) string {
	trimmed := trimLeadingSpace(raw)
	if len(trimmed) == 0 || string(trimmed) == "null" {
		return ""
	}
	var s string
	if err := json.Unmarshal(trimmed, &s); err == nil {
		return strings.TrimSpace(s)
	}
	var obj map[string]any
	if err := json.Unmarshal(trimmed, &obj); err != nil {
		return ""
	}
	var out []string
	for _, key := range []string{"combinedOutput", "combined_output", "output", "stdout", "stderr", "content"} {
		if val, ok := obj[key].(string); ok && strings.TrimSpace(val) != "" {
			out = append(out, val)
		}
	}
	return strings.Join(out, "\n")
}

// acpCutTail keeps the trailing limit bytes of s on a UTF-8 rune boundary,
// prefixing acpTailTruncationMarker when earlier output was dropped.
func acpCutTail(s string, limit int) string {
	if limit <= 0 || len(s) <= limit {
		return s
	}
	if strings.HasPrefix(s, acpTailTruncationMarker) && len(s) <= limit+len(acpTailTruncationMarker) {
		return s
	}
	start := len(s) - limit
	for start < len(s) && !utf8.RuneStart(s[start]) {
		start++
	}
	return acpTailTruncationMarker + s[start:]
}

// acpCut cuts s to at most limit bytes, on a rune boundary, saying so.
func acpCut(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	cut := limit
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + fmt.Sprintf("\n... (%d more bytes)", len(s)-cut)
}

// label names a call for its line, and says whether the name tells what
// the call works on: a title that describes the call, or a bare tool name
// with the file or the command it works on.
func (t *acpToolState) label(cwd string) (string, bool) {
	name := acpSingleLine(t.title, acpTitleRunes)
	if name == "" {
		name = strings.TrimSpace(t.kind)
	}
	if name == "" {
		name = "tool"
	}
	if !acpBareToolName(name, t.kind) {
		return name, true
	}
	if subject := t.subject(cwd); subject != "" {
		return name + " " + subject, true
	}
	return name, false
}

// acpTitleRunes bounds a single-line ACP tool title before surfaces render it.
const acpTitleRunes = 160

// acpSingleLine collapses newlines and runs of whitespace into single spaces
// and caps the string at limit runes so a multi-line command never breaks a
// single-line tool row.
func acpSingleLine(s string, limit int) string {
	s = strings.Join(strings.Fields(s), " ")
	if limit > 0 {
		if r := []rune(s); len(r) > limit {
			return string(r[:limit]) + "..."
		}
	}
	return s
}

// acpBareToolName reports whether a title names the tool and nothing else:
// empty, the call's kind, or one word with no path or quote in it ("read",
// "bash", "Terminal").
func acpBareToolName(title, kind string) bool {
	title = strings.TrimSpace(title)
	return title == "" || strings.EqualFold(title, kind) || !strings.ContainsAny(title, " /\\.`\"'")
}

// acpSubjectKeys are the fields of a tool's input that name what it works
// on, in the order they are looked for.
var acpSubjectKeys = []string{"command", "cmd", "filePath", "file_path", "path", "pattern", "query", "url"}

// subject is what a call works on: its first file, by its path in cwd when
// it lies there, else the first field of its input that names it, on one
// line and cut short.
func (t *acpToolState) subject(cwd string) string {
	for _, l := range t.locations {
		if p := strings.TrimSpace(l.Path); p != "" {
			return acpShortPath(p, cwd)
		}
	}
	var input map[string]json.RawMessage
	if json.Unmarshal(t.rawInput, &input) != nil {
		return ""
	}
	for _, k := range acpSubjectKeys {
		raw, ok := input[k]
		if !ok {
			continue
		}
		var v string
		if json.Unmarshal(raw, &v) != nil {
			var parts []string
			if json.Unmarshal(raw, &parts) != nil {
				continue
			}
			v = strings.Join(parts, " ")
		}
		if v = strings.Join(strings.Fields(v), " "); v == "" {
			continue
		}
		if k == "filePath" || k == "file_path" || k == "path" {
			v = acpShortPath(v, cwd)
		}
		if r := []rune(v); len(r) > acpSubjectRunes {
			v = string(r[:acpSubjectRunes]) + "..."
		}
		return v
	}
	return ""
}

// acpSubjectRunes bounds what a tool line quotes of a call's input.
const acpSubjectRunes = 100

// acpShortPath is p relative to cwd when it lies inside it, else p.
func acpShortPath(p, cwd string) string {
	if cwd == "" || !filepath.IsAbs(p) {
		return p
	}
	rel, err := filepath.Rel(cwd, p)
	if err != nil || rel == "." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || rel == ".." {
		return p
	}
	return filepath.ToSlash(rel)
}

// mergedPermission fills a permission request with what earlier updates
// said about the same tool call: an agent may send the request with the
// tool call's id alone.
//
// The call is also shown before the person is asked: an editor renders a
// prompt only for a call it has seen, and the web UI puts the prompt under
// the call's row.
func (s *acpStreamState) mergedPermission(req acpPermissionRequest) acpPermissionRequest {
	if req.ToolCall.ToolCallID == "" {
		return req
	}
	t := s.toolOf(req.ToolCall.ToolCallID)
	if t.title == "" {
		t.title = strings.TrimSpace(req.ToolCall.Title)
	}
	if t.kind == "" {
		t.kind = req.ToolCall.Kind
	}
	if len(t.content) == 0 {
		t.content = req.ToolCall.Content
	}
	if len(t.rawInput) == 0 && len(req.ToolCall.RawInput) > 0 && string(req.ToolCall.RawInput) != "null" {
		t.rawInput = req.ToolCall.RawInput
	}
	if len(t.locations) == 0 {
		t.locations = req.ToolCall.Locations
	}
	s.report(t, true)
	if strings.TrimSpace(req.ToolCall.Title) == "" {
		req.ToolCall.Title = t.title
	}
	if req.ToolCall.Kind == "" {
		req.ToolCall.Kind = t.kind
	}
	if len(req.ToolCall.Content) == 0 {
		req.ToolCall.Content = t.content
	}
	if len(req.ToolCall.RawInput) == 0 || string(req.ToolCall.RawInput) == "null" {
		req.ToolCall.RawInput = t.rawInput
	}
	if len(req.ToolCall.Locations) == 0 {
		req.ToolCall.Locations = t.locations
	}
	return req
}

// acpContentText reads the text of a content block; other kinds become a
// short note.
func acpContentText(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var c struct {
		Type string `json:"type"`
		Text string `json:"text"`
		URI  string `json:"uri"`
		Name string `json:"name"`
	}
	if err := json.Unmarshal(raw, &c); err != nil {
		return ""
	}
	switch c.Type {
	case "text", "", "reasoning":
		return c.Text
	case "resource_link":
		if c.Name != "" {
			return "[" + c.Name + "](" + c.URI + ")"
		}
		return c.URI
	case "image", "audio", "resource":
		return "[" + c.Type + "]"
	default:
		// A kind this client does not know says nothing it could show.
		return ""
	}
}

// acpContentType reads the type of a content block.
func acpContentType(raw json.RawMessage) string {
	var c struct {
		Type string `json:"type"`
	}
	_ = json.Unmarshal(raw, &c)
	return c.Type
}

func (s *acpStreamState) partial() *Response {
	return &Response{Content: s.text.String(), Reasoning: s.reasoning.String(), StopReason: "end_turn"}
}

// acpStopNotes say why an agent stopped short of an ordinary end. Coddy's
// own stop reasons are not used for them: max_tokens would have the loop ask
// the agent to go on in words written for a model.
var acpStopNotes = map[string]string{
	"max_tokens":        "(the agent stopped: it reached its output limit)",
	"max_turn_requests": "(the agent stopped: it reached its limit of model requests for one prompt)",
	"refusal":           "(the agent refused to continue)",
}

func (s *acpStreamState) finish(res acpsdk.PromptResponse) *Response {
	s.endTools()
	if note := acpStopNotes[string(res.StopReason)]; note != "" {
		if s.text.Len() > 0 {
			note = "\n\n" + note
		}
		s.addText(note)
	}
	if strings.TrimSpace(s.text.String()) == "" {
		s.addText(acpEmptyAnswer)
	}
	r := s.partial()
	if u := res.Usage; u != nil {
		var cachedRead, cachedWrite int
		if u.CachedReadTokens != nil {
			cachedRead = *u.CachedReadTokens
			r.CachedInputTokens = cachedRead
		}
		if u.CachedWriteTokens != nil {
			cachedWrite = *u.CachedWriteTokens
		}
		inputTokens := u.InputTokens
		// PineCode/Coddy treats Response.InputTokens as total prompt tokens
		// (inclusive of cached reads and cache writes). Some ACP agents report
		// inputTokens disjoint from cachedReadTokens/cachedWriteTokens; detect
		// both Turn 1 (cachedWrite > 0, cachedRead == 0) and later turns.
		if (cachedRead > 0 || cachedWrite > 0) &&
			(inputTokens < cachedRead || (u.TotalTokens > 0 && inputTokens+cachedRead+cachedWrite+u.OutputTokens == u.TotalTokens)) {
			inputTokens += cachedRead + cachedWrite
		}
		r.InputTokens = inputTokens
		r.OutputTokens = u.OutputTokens
		r.CacheWriteInputTokens = cachedWrite
		if u.ThoughtTokens != nil {
			r.ReasoningTokens = *u.ThoughtTokens
		}
	}
	return r
}

// applySelection brings the session to the model, mode and reasoning level
// the call asks for; what the call does not name goes back to what the
// session started with, so a choice of an earlier turn never sticks.
func (p *acpProvider) applySelection(ctx context.Context, proc *acpProcess, sessionID string, conv *Conversation) error {
	def := proc.defaultsOf(sessionID)
	model := strings.TrimSpace(p.in.Model)
	if model == "" || model == acpDefaultModel {
		model = def.model
	}
	if model != "" {
		if err := proc.selectModel(ctx, sessionID, model); err != nil {
			return err
		}
	}
	mode := ""
	if strings.EqualFold(conv.Mode, "plan") {
		mode = p.in.ACP.Modes.For("plan")
		if mode == "" {
			mode = proc.offeredModeMatching(sessionID, "plan")
		}
	} else if explicit := strings.TrimSpace(conv.ACPMode); explicit != "" {
		// Only apply an explicit session ACPMode when this agent actually
		// offers it; switching to another ACP provider degrades gracefully.
		if proc.hasOfferedMode(sessionID, explicit) {
			mode = explicit
		}
	} else {
		mode = p.in.ACP.Modes.For(conv.Mode)
	}
	if mode == "" {
		mode = def.mode
	}
	if mode != "" {
		if err := proc.selectMode(ctx, sessionID, mode); err != nil {
			return err
		}
		if conv.OnModeChanged != nil {
			conv.OnModeChanged(mode)
		}
	}
	// The reasoning level is a preference, not a guarantee: a mode change
	// may move it on the agent's side, and some agents refuse a level a
	// mode does not take. A level this call does not ask for undoes only a
	// level an earlier call set; a refusal leaves the agent's own.
	thought := proc.offeredThought(sessionID, p.in.ReasoningEffort)
	if thought == "" {
		thought = proc.thoughtToUndo(sessionID, def.thought)
	}
	if thought != "" {
		if err := proc.selectThought(ctx, sessionID, thought); err != nil {
			var acpErr *ACPError
			if !errors.As(err, &acpErr) || (acpErr.Kind != ACPErrorSelect && acpErr.Kind != ACPErrorRPC) {
				return err
			}
			proc.log.DebugContext(ctx, "acp agent kept its own reasoning level", "agent", proc.spec.label(), "level", thought, "error", err)
		}
	}
	// Apply explicit session-level dynamic configOptions chosen by the user.
	if conv != nil && len(conv.ACPConfig) > 0 {
		st := proc.stateOf(sessionID)
		for configID, rawVal := range conv.ACPConfig {
			if configID == "" || configID == "model" || configID == "mode" || configID == "thought_level" {
				continue
			}
			var found *acpConfigOption
			for i := range st.ConfigOptions {
				if st.ConfigOptions[i].ID == configID {
					found = &st.ConfigOptions[i]
					break
				}
			}
			if found == nil {
				continue
			}
			switch v := rawVal.(type) {
			case bool:
				if found.Type == "boolean" {
					if cur, ok := found.currentBool(); !ok || cur != v {
						if err := proc.setOptionBool(ctx, sessionID, configID, v); err != nil {
							proc.log.DebugContext(ctx, "acp dynamic boolean config option rejected", "agent", proc.spec.label(), "configId", configID, "error", err)
						}
					}
				}
			case string:
				if v != "" && (found.Type == "" || found.Type == "select") && found.current() != v {
					if err := proc.setOption(ctx, sessionID, configID, v); err != nil {
						proc.log.DebugContext(ctx, "acp dynamic select config option rejected", "agent", proc.spec.label(), "configId", configID, "error", err)
					}
				}
			}
		}
	}
	return nil
}

func isACPReadOnlyKind(kind string) bool {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "read", "search", "fetch", "think":
		return true
	default:
		return false
	}
}

// acpClassifyPermissionOption normalizes an ACP permission option's kind into
// one of the four canonical ACP kinds ("allow_once", "allow_always",
// "reject_once", "reject_always"). When an agent omits kind or uses non-standard
// labels (common in third-party MCP/ACP adapters), it falls back to matching
// optionId and name so approvals never silently degrade into rejections.
func acpClassifyPermissionOption(o acpPermissionOption) string {
	switch strings.ToLower(strings.TrimSpace(o.Kind)) {
	case "allow_once", "allow_always", "reject_once", "reject_always":
		return strings.ToLower(strings.TrimSpace(o.Kind))
	}
	hay := strings.ToLower(strings.TrimSpace(o.Kind + " " + o.OptionID + " " + o.Name))
	if hay == "" {
		return ""
	}
	isAlways := strings.Contains(hay, "always") || strings.Contains(hay, "forever") || strings.Contains(hay, "permanent") || strings.Contains(hay, "remember")
	isReject := strings.Contains(hay, "reject") || strings.Contains(hay, "deny") || strings.Contains(hay, "decline") || strings.Contains(hay, "refuse") || strings.Contains(hay, "cancel") || strings.Contains(hay, "block") || strings.Contains(hay, "abort")
	isAllow := strings.Contains(hay, "allow") || strings.Contains(hay, "approve") || strings.Contains(hay, "accept") || strings.Contains(hay, "permit") || strings.Contains(hay, "confirm") || strings.Contains(hay, "proceed") || strings.Contains(hay, "grant") || hay == "yes" || strings.HasPrefix(hay, "yes ") || strings.HasSuffix(hay, " yes")
	switch {
	case isReject && !isAllow:
		if isAlways {
			return "reject_always"
		}
		return "reject_once"
	case isAllow:
		if isAlways {
			return "allow_always"
		}
		return "allow_once"
	default:
		return ""
	}
}

// decidePermission answers the agent's request to run one of its tools.
func (p *acpProvider) decidePermission(ctx context.Context, proc *acpProcess, conv *Conversation, req acpPermissionRequest) acpPermissionOutcome {
	// Check extension flavors first: e.g. agy's interaction_* requests share
	// session/request_permission but are actually user-choice questions.
	if proc != nil {
		if elicitReq, translate, ok := proc.extractPermissionQuestion(req); ok {
			if conv == nil || conv.AskElicitation == nil {
				return acpPermissionOutcome{Outcome: "cancelled"}
			}
			ans, err := conv.AskElicitation(ctx, elicitReq)
			if ctx.Err() != nil || err != nil {
				return acpPermissionOutcome{Outcome: "cancelled"}
			}
			return translate(ans)
		}
		req.Options = proc.filterPermissionOptions(req)
	}
	toolLabel := strings.TrimSpace(req.ToolCall.Title)
	if toolLabel == "" {
		toolLabel = strings.TrimSpace(req.ToolCall.Kind)
	}
	if toolLabel == "" {
		toolLabel = "ACP tool"
	}
	if (conv.Mode == "plan" || conv.Mode == "ask") && !isACPReadOnlyKind(req.ToolCall.Kind) {
		// Plan/Ask modes disallow writes; allow read-only ACP/MCP tools to proceed
		// to normal permission evaluation while explicitly notifying on write blocks.
		if conv.OnNotice != nil {
			conv.OnNotice(ACPNotice{
				Severity:    "warning",
				Title:       "Permission blocked in " + conv.Mode + " mode",
				Description: toolLabel,
				Kind:        "notice",
			})
		}
		return acpAnswer(req.Options, "reject_once", "reject_always")
	}
	switch p.in.ACP.EffectivePermissions() {
	case config.ACPPermissionsAllow:
		return acpAnswer(req.Options, "allow_once", "allow_always")
	case config.ACPPermissionsDeny:
		if conv.OnNotice != nil {
			conv.OnNotice(ACPNotice{
				Severity:    "warning",
				Title:       "Permission denied by ACP provider policy",
				Description: toolLabel,
				Kind:        "notice",
			})
		}
		return acpAnswer(req.Options, "reject_once", "reject_always")
	}
	switch {
	case conv.PermissionMode == config.PermModeBypass:
		return acpAnswer(req.Options, "allow_once", "allow_always")
	case conv.PermissionMode == config.PermModeAcceptEdits && req.ToolCall.Kind == "edit":
		return acpAnswer(req.Options, "allow_once", "allow_always")
	}
	if conv.AskPermission == nil {
		if conv.OnNotice != nil {
			conv.OnNotice(ACPNotice{
				Severity:    "warning",
				Title:       "Permission request declined (no interactive handler)",
				Description: toolLabel,
				Kind:        "notice",
			})
		}
		return acpAnswer(req.Options, "reject_once", "reject_always")
	}
	options, back := acpPromptOptionsWithProc(proc, req.Options)
	answer, err := conv.AskPermission(ctx, PermissionRequest{
		ToolCallID: req.ToolCall.ToolCallID,
		Title:      req.ToolCall.Title,
		Kind:       req.ToolCall.Kind,
		Body:       acpPermissionBody(req.ToolCall),
		Options:    options,
	})
	if ctx.Err() != nil {
		// The prompt was cancelled while the person decided.
		return acpPermissionOutcome{Outcome: "cancelled"}
	}
	if err == nil && !answer.Cancelled {
		if id, ok := back[answer.OptionID]; ok {
			return acpPermissionOutcome{Outcome: "selected", OptionID: id}
		}
		if answer.OptionID == coddyOptionAllowAlways {
			if id, ok := back[coddyOptionAllow]; ok {
				return acpPermissionOutcome{Outcome: "selected", OptionID: id}
			}
		}
	}
	// A refusal, a dismissed prompt or nobody to answer: the agent is told
	// no, not that the turn ended.
	return acpAnswer(req.Options, "reject_once", "reject_always")
}

// acpAnswer selects the agent's first option of the kinds, in order; with
// none of them offered the request is answered cancelled.
func acpAnswer(options []acpPermissionOption, kinds ...string) acpPermissionOutcome {
	for _, k := range kinds {
		for _, o := range options {
			if acpClassifyPermissionOption(o) == k {
				return acpPermissionOutcome{Outcome: "selected", OptionID: o.OptionID}
			}
		}
	}
	return acpPermissionOutcome{Outcome: "cancelled"}
}

// The option ids of Coddy's own permission prompts (internal/permission):
// every surface knows them, a surface's shortcut answers (bypass, a refusal
// nobody saw) use them, and the web UI draws the reject button by its id.
const (
	coddyOptionAllow       = "allow"
	coddyOptionAllowAlways = "allow_always"
	coddyOptionReject      = "reject"
)

// acpPromptOptionsWithProc turns the agent's options into the options of Coddy's
// prompt - allow, allow always when the agent offers it, reject - and the
// map back to the agent's option ids.
func acpPromptOptionsWithProc(proc *acpProcess, agent []acpPermissionOption) ([]PermissionOption, map[string]string) {
	first := func(kinds ...string) (acpPermissionOption, string, bool) {
		for _, k := range kinds {
			for _, o := range agent {
				if classified := acpClassifyPermissionOption(o); classified == k {
					return o, classified, true
				}
			}
		}
		return acpPermissionOption{}, "", false
	}
	var out []PermissionOption
	back := map[string]string{}
	add := func(id, name, kind string, o acpPermissionOption) {
		label := strings.TrimSpace(o.Name)
		if label == "" {
			label = name
		}
		warning := ""
		if proc != nil {
			warning = proc.permissionOptionWarning(o)
		}
		out = append(out, PermissionOption{ID: id, Name: label, Kind: kind, Warning: warning})
		back[id] = o.OptionID
	}
	if o, kind, ok := first("allow_once", "allow_always"); ok {
		// The kind the agent gave it: an agent offering only "always" makes
		// this allow a permanent one, and a surface drawing by kind says so.
		add(coddyOptionAllow, "Allow", kind, o)
	}
	if o, _, ok := first("allow_always"); ok && back[coddyOptionAllow] != o.OptionID {
		add(coddyOptionAllowAlways, "Allow always", "allow_always", o)
	}
	if o, kind, ok := first("reject_once", "reject_always"); ok {
		add(coddyOptionReject, "Reject", kind, o)
	} else {
		// The person can always say no; the agent then hears cancelled.
		out = append(out, PermissionOption{ID: coddyOptionReject, Name: "Reject", Kind: "reject_once"})
	}
	return out, back
}

// acpPermissionBody renders a tool call's content for the permission prompt.
func acpPermissionBody(tc acpPermissionToolCall) string {
	parts := acpToolContentParts(tc.Content)
	if len(parts) == 0 && len(tc.RawInput) > 0 && string(tc.RawInput) != "null" {
		parts = append(parts, truncateForLog(string(tc.RawInput), 4000))
	}
	var paths []string
	for _, l := range tc.Locations {
		if l.Path != "" {
			paths = append(paths, l.Path)
		}
	}
	if len(paths) > 0 {
		parts = append(parts, "Paths: "+strings.Join(paths, ", "))
	}
	return strings.Join(parts, "\n\n")
}

// acpToolContentParts renders the content items of a tool call: a text as
// itself, an edit as the lines it takes out and puts in.
func acpToolContentParts(content []json.RawMessage) []string {
	return acpToolContentPartsWithTerminals(content, nil)
}

func acpToolContentPartsWithTerminals(content []json.RawMessage, termReader func(string) (string, bool)) []string {
	var parts []string
	for _, raw := range content {
		var item struct {
			Type       string          `json:"type"`
			Content    json.RawMessage `json:"content"`
			Path       string          `json:"path"`
			OldText    *string         `json:"oldText"`
			NewText    string          `json:"newText"`
			TerminalID string          `json:"terminalId"`
			Patch      *struct {
				Unified string `json:"unified"`
			} `json:"patch"`
		}
		if err := json.Unmarshal(raw, &item); err != nil {
			continue
		}
		switch item.Type {
		case "content":
			if t := acpContentText(item.Content); strings.TrimSpace(t) != "" {
				parts = append(parts, t)
			}
		case "terminal":
			if termReader != nil && item.TerminalID != "" {
				if out, ok := termReader(item.TerminalID); ok && strings.TrimSpace(out) != "" {
					parts = append(parts, out)
				}
			}
		case "diff":
			if item.Patch != nil && strings.TrimSpace(item.Patch.Unified) != "" {
				parts = append(parts, item.Patch.Unified)
				continue
			}
			var b strings.Builder
			fmt.Fprintf(&b, "Edit %s\n", item.Path)
			if item.OldText != nil {
				for _, l := range strings.Split(*item.OldText, "\n") {
					b.WriteString("- " + l + "\n")
				}
			}
			for _, l := range strings.Split(item.NewText, "\n") {
				b.WriteString("+ " + l + "\n")
			}
			parts = append(parts, strings.TrimRight(b.String(), "\n"))
		}
	}
	return parts
}

// acpPermissions answers the permission requests of one prompt, each in a
// goroutine of its own so the stream keeps flowing while a person decides.
type acpPermissions struct {
	proc    *acpProcess
	mu      sync.Mutex
	pending map[chan<- acpPermissionOutcome]context.CancelFunc
	closed  bool
	// settled is signalled when a request is answered.
	settled chan struct{}
}

func newACPPermissions(proc *acpProcess) *acpPermissions {
	return &acpPermissions{proc: proc, pending: map[chan<- acpPermissionOutcome]context.CancelFunc{}, settled: make(chan struct{}, 1)}
}

// waiting reports whether a request waits for its answer.
func (a *acpPermissions) waiting() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.pending) > 0
}

func (a *acpPermissions) handle(ctx context.Context, reply chan<- acpPermissionOutcome, decide func(context.Context) acpPermissionOutcome) {
	a.mu.Lock()
	if a.closed {
		a.mu.Unlock()
		answer(reply, acpPermissionOutcome{Outcome: "cancelled"})
		return
	}
	pctx, cancel := context.WithCancel(ctx)
	a.pending[reply] = cancel
	a.mu.Unlock()
	go func() {
		outcome := decide(pctx)
		a.mu.Lock()
		_, still := a.pending[reply]
		delete(a.pending, reply)
		a.mu.Unlock()
		cancel()
		if still {
			// Not taken by cancelAll in the meantime: once a prompt is
			// cancelled, every request it held is answered cancelled.
			answer(reply, outcome)
		}
		select {
		case a.settled <- struct{}{}:
		default:
		}
	}()
}

// cancelAll answers every pending request cancelled, as the protocol asks of
// a client that cancels the prompt, and refuses any later one.
func (a *acpPermissions) cancelAll() {
	a.mu.Lock()
	a.closed = true
	pending := a.pending
	a.pending = map[chan<- acpPermissionOutcome]context.CancelFunc{}
	a.mu.Unlock()
	for reply, cancel := range pending {
		cancel()
		answer(reply, acpPermissionOutcome{Outcome: "cancelled"})
	}
}

// decideElicitation forwards an ACP elicitation/create request to the session's
// form dock and translates the user's answer back to ACP wire shape.
func (p *acpProvider) decideElicitation(ctx context.Context, conv *Conversation, req acpElicitationRequest) acpElicitationOutcome {
	if conv == nil || conv.AskElicitation == nil {
		return acpElicitationOutcome{Action: "cancel"}
	}
	ans, err := conv.AskElicitation(ctx, ElicitationRequest{
		SessionID:       req.SessionID,
		ToolCallID:      req.ToolCallID,
		Mode:            req.Mode,
		Message:         req.Message,
		RequestedSchema: append([]byte(nil), req.RequestedSchema...),
		URL:             req.URL,
		ElicitationID:   req.ElicitationID,
	})
	if err != nil {
		return acpElicitationOutcome{Action: "cancel"}
	}
	switch ans.Action {
	case "accept":
		return acpElicitationOutcome{Action: "accept", Content: ans.Content}
	case "decline":
		return acpElicitationOutcome{Action: "decline"}
	default:
		return acpElicitationOutcome{Action: "cancel"}
	}
}

// acpElicitations answers elicitation/create requests of one prompt in separate
// goroutines so the stream keeps flowing while the person answers.
type acpElicitations struct {
	proc    *acpProcess
	mu      sync.Mutex
	pending map[chan<- acpElicitationOutcome]context.CancelFunc
	closed  bool
	settled chan struct{}
}

func newACPElicitations(proc *acpProcess) *acpElicitations {
	return &acpElicitations{
		proc:    proc,
		pending: map[chan<- acpElicitationOutcome]context.CancelFunc{},
		settled: make(chan struct{}, 1),
	}
}

func (a *acpElicitations) waiting() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.pending) > 0
}

func (a *acpElicitations) handle(ctx context.Context, reply chan<- acpElicitationOutcome, decide func(context.Context) acpElicitationOutcome) {
	a.mu.Lock()
	if a.closed {
		a.mu.Unlock()
		answerElicitation(reply, acpElicitationOutcome{Action: "cancel"})
		return
	}
	ectx, cancel := context.WithCancel(ctx)
	a.pending[reply] = cancel
	a.mu.Unlock()
	go func() {
		outcome := decide(ectx)
		a.mu.Lock()
		_, still := a.pending[reply]
		delete(a.pending, reply)
		a.mu.Unlock()
		cancel()
		if still {
			answerElicitation(reply, outcome)
		}
		select {
		case a.settled <- struct{}{}:
		default:
		}
	}()
}

func (a *acpElicitations) cancelAll() {
	a.mu.Lock()
	a.closed = true
	pending := a.pending
	a.pending = map[chan<- acpElicitationOutcome]context.CancelFunc{}
	a.mu.Unlock()
	for reply, cancel := range pending {
		cancel()
		answerElicitation(reply, acpElicitationOutcome{Action: "cancel"})
	}
}

// acpResumeDelta checks whether afterDigest matches an earlier message in
// history and returns the unsent suffix plus a reconstructed acpRecordEntry
// prefix covering everything the resumed ACP session already holds.
func acpResumeDelta(history []Message, afterDigest string) (delta []Message, prefix []acpRecordEntry, ok bool) {
	if afterDigest == "" || len(history) == 0 {
		return nil, nil, false
	}
	matchIdx := -1
	for i := len(history) - 1; i >= 0; i-- {
		if acpMessageDigest(history[i]) == afterDigest {
			matchIdx = i
			break
		}
	}
	if matchIdx < 0 {
		return nil, nil, false
	}
	start := matchIdx + 1
	hasOwnReply := false
	if start < len(history) && history[start].Role == RoleAssistant && len(history[start].ToolCalls) == 0 {
		hasOwnReply = true
		start++
	}
	if start >= len(history) {
		return nil, nil, false
	}
	prefix = make([]acpRecordEntry, 0, start)
	for i := 0; i <= matchIdx; i++ {
		prefix = append(prefix, acpRecordEntry{digest: acpMessageDigest(history[i])})
	}
	if hasOwnReply {
		prefix = append(prefix, acpRecordEntry{ownReply: true})
	}
	return history[start:], prefix, true
}

// canClose reports whether the agent supports session/close.
func (p *acpProcess) canClose() bool {
	return p.caps.close || p.init.AgentCapabilities.SessionCapabilities.Close != nil
}

func (p *acpProcess) acpMCPServersPayload(conv *Conversation) []any {
	if conv == nil {
		return []any{}
	}
	out := make([]any, 0, len(conv.MCPServers)+1)
	seen := map[string]bool{}

	// Prefer MCP-over-ACP gateway when the agent advertises mcpCapabilities.acp
	// and a workspace bridge is attached.
	if p.caps.acpMCP && conv.MCPBridge != nil {
		if sid := strings.TrimSpace(conv.MCPBridge.ServerID()); sid != "" {
			name := strings.TrimSpace(conv.MCPBridge.ServerName())
			if name == "" {
				name = sid
			}
			out = append(out, map[string]any{
				"type":     "acp",
				"name":     name,
				"serverId": sid,
			})
			seen[name] = true
		}
	}

	allowHTTP := p.caps.httpMCP || p.acceptsUnadvertisedHTTPMCP()
	allowSSE := p.caps.sseMCP
	allowStdio := p.caps.stdioMCP || p.acceptsUnadvertisedStdioMCP()

	for _, s := range conv.MCPServers {
		name := strings.TrimSpace(s.Name)
		if name == "" || seen[name] {
			continue
		}
		transport := strings.ToLower(strings.TrimSpace(s.Transport))
		if transport == "" {
			switch {
			case strings.TrimSpace(s.ServerID) != "":
				transport = "acp"
			case strings.TrimSpace(s.Command) != "":
				transport = "stdio"
			case strings.TrimSpace(s.URL) != "":
				transport = "http"
			}
		}
		switch transport {
		case "acp":
			if !p.caps.acpMCP {
				continue
			}
			sid := strings.TrimSpace(s.ServerID)
			if sid == "" {
				continue
			}
			out = append(out, map[string]any{
				"type":     "acp",
				"name":     name,
				"serverId": sid,
			})
			seen[name] = true
		case "http", "sse":
			if transport == "http" && !allowHTTP {
				continue
			}
			if transport == "sse" && !allowSSE {
				continue
			}
			url := strings.TrimSpace(s.URL)
			if url == "" {
				continue
			}
			headers := make([]map[string]string, 0, len(s.Headers))
			for k, v := range s.Headers {
				if strings.TrimSpace(k) == "" {
					continue
				}
				headers = append(headers, map[string]string{"name": k, "value": v})
			}
			out = append(out, map[string]any{
				"type":    transport,
				"name":    name,
				"url":     url,
				"headers": headers,
			})
			seen[name] = true
		case "stdio":
			if !allowStdio {
				continue
			}
			cmd := strings.TrimSpace(s.Command)
			if cmd == "" {
				continue
			}
			args := s.Args
			if args == nil {
				args = []string{}
			}
			envList := make([]map[string]string, 0, len(s.Env))
			for k, v := range s.Env {
				if strings.TrimSpace(k) == "" {
					continue
				}
				envList = append(envList, map[string]string{"name": k, "value": v})
			}
			entry := map[string]any{
				"name":    name,
				"command": cmd,
				"args":    args,
				"env":     envList,
			}
			if p.init.ProtocolVersion >= 2 {
				entry["type"] = "stdio"
			}
			out = append(out, entry)
			seen[name] = true
		}
	}
	return out
}

func (p *acpProcess) recordOpenedSession(st acpSessionState) {
	p.opened.Add(1)
	var def acpSessionDefaults
	if opt, ok := optionOf(st.ConfigOptions, "model"); ok {
		def.model = opt.current()
	} else if st.Models != nil {
		def.model = st.Models.CurrentModelID
	}
	if opt, ok := optionOf(st.ConfigOptions, "mode"); ok {
		def.mode = opt.current()
	} else if st.Modes != nil {
		def.mode = st.Modes.CurrentModeID
	}
	if opt, ok := optionOf(st.ConfigOptions, "thought_level"); ok {
		def.thought = opt.current()
	}
	p.mu.Lock()
	p.states[st.SessionID] = &st
	p.defaults[st.SessionID] = def
	p.mu.Unlock()
	if modes, cur := acpModesOf(st); len(modes) > 0 || cur != "" {
		recordACPModes(p.spec.name, modes, cur)
	}
	if extra := acpExtraConfigOptionsOf(st.ConfigOptions); len(extra) > 0 {
		recordACPConfigOptions(p.spec.name, extra)
	}
}

func (p *acpProcess) recordExtensionMeta(raw json.RawMessage) {
	if len(raw) == 0 || len(p.exts) == 0 {
		return
	}
	for _, ext := range p.exts {
		extracted := ext.ExtractSessionMeta(raw)
		if len(extracted) == 0 {
			continue
		}
		p.mu.Lock()
		if p.extMeta == nil {
			p.extMeta = map[string]any{}
		}
		for k, v := range extracted {
			p.extMeta[k] = v
		}
		p.mu.Unlock()
	}
}

// newSession opens an ACP session in cwd and keeps its state and defaults.
func (p *acpProcess) newSession(ctx context.Context, cwd string, conv *Conversation) (string, error) {
	req := map[string]any{
		"cwd":        cwd,
		"mcpServers": p.acpMCPServersPayload(conv),
	}
	if p.caps.additionalDirs && conv != nil && len(conv.AdditionalDirectories) > 0 {
		req["additionalDirectories"] = conv.AdditionalDirectories
	}
	for _, ext := range p.exts {
		ext.DecorateNewSession(req, conv, p.capMeta)
	}
	var raw json.RawMessage
	if err := p.call(ctx, "session/new", req, &raw); err != nil {
		return "", err
	}
	var st acpSessionState
	if err := json.Unmarshal(raw, &st); err != nil {
		return "", &ACPError{Kind: ACPErrorRPC, Agent: p.spec.label(), Method: "session/new", Message: "undecodable result: " + err.Error()}
	}
	if st.SessionID == "" {
		return "", &ACPError{Kind: ACPErrorRPC, Agent: p.spec.label(), Method: "session/new", Message: "no sessionId in the result"}
	}
	p.recordExtensionMeta(raw)
	p.recordOpenedSession(st)
	return st.SessionID, nil
}

// forkSession forks an existing ACP session via standard session/fork when the
// agent advertises sessionCapabilities.fork.
func (p *acpProcess) forkSession(ctx context.Context, sourceSessionID, cwd string, conv *Conversation) (string, error) {
	if sourceSessionID == "" {
		return "", errors.New("empty source session id")
	}
	if !p.caps.fork {
		return "", errors.New("agent does not advertise session/fork")
	}
	req := map[string]any{
		"sessionId":  sourceSessionID,
		"cwd":        cwd,
		"mcpServers": p.acpMCPServersPayload(conv),
	}
	if p.caps.additionalDirs && conv != nil && len(conv.AdditionalDirectories) > 0 {
		req["additionalDirectories"] = conv.AdditionalDirectories
	}
	var raw json.RawMessage
	if err := p.call(ctx, "session/fork", req, &raw); err != nil {
		return "", err
	}
	var st acpSessionState
	if err := json.Unmarshal(raw, &st); err != nil {
		return "", &ACPError{Kind: ACPErrorRPC, Agent: p.spec.label(), Method: "session/fork", Message: "undecodable result: " + err.Error()}
	}
	if st.SessionID == "" {
		return "", &ACPError{Kind: ACPErrorRPC, Agent: p.spec.label(), Method: "session/fork", Message: "no sessionId in the result"}
	}
	p.recordExtensionMeta(raw)
	p.recordOpenedSession(st)
	return st.SessionID, nil
}

// resumeSession re-attaches to an existing ACP session via standard
// session/resume (preferred, no history replay) or session/load.
func (p *acpProcess) resumeSession(ctx context.Context, sessionID, cwd string, conv *Conversation) (string, error) {
	if sessionID == "" {
		return "", errors.New("empty session id")
	}
	req := map[string]any{
		"sessionId":  sessionID,
		"cwd":        cwd,
		"mcpServers": p.acpMCPServersPayload(conv),
	}
	if p.caps.additionalDirs && conv != nil && len(conv.AdditionalDirectories) > 0 {
		req["additionalDirectories"] = conv.AdditionalDirectories
	}
	var methods []string
	if p.caps.resume {
		methods = append(methods, "session/resume")
	}
	if p.caps.load {
		methods = append(methods, "session/load")
	}
	if len(methods) == 0 {
		return "", errors.New("agent does not advertise session/resume or loadSession")
	}
	var lastErr error
	for _, method := range methods {
		if method == "session/load" {
			st, err := p.loadSessionWithReplayGuard(ctx, sessionID, req)
			if err != nil {
				lastErr = err
				continue
			}
			p.recordOpenedSession(st)
			return st.SessionID, nil
		}
		var raw json.RawMessage
		if err := p.call(ctx, method, req, &raw); err != nil {
			lastErr = err
			continue
		}
		var st acpSessionState
		if len(raw) > 0 {
			_ = json.Unmarshal(raw, &st)
		}
		if st.SessionID == "" {
			st.SessionID = sessionID
		}
		p.recordExtensionMeta(raw)
		p.recordOpenedSession(st)
		return st.SessionID, nil
	}
	return "", lastErr
}

// loadSessionWithReplayGuard executes session/load while suppressing historical
// replay notifications from sinks and supporting replay_idle readiness when an
// agent replays history and never sends the final session/load RPC response.
func (p *acpProcess) loadSessionWithReplayGuard(ctx context.Context, sessionID string, req map[string]any) (acpSessionState, error) {
	gate := &acpLoadGate{}
	p.mu.Lock()
	p.loading[sessionID] = gate
	p.mu.Unlock()
	removeGate := func() {
		p.mu.Lock()
		if p.loading[sessionID] == gate {
			delete(p.loading, sessionID)
		}
		p.mu.Unlock()
	}

	type callRes struct {
		raw json.RawMessage
		err error
	}
	done := make(chan callRes, 1)
	go func() {
		var raw json.RawMessage
		err := p.call(ctx, "session/load", req, &raw)
		done <- callRes{raw: raw, err: err}
	}()

	idleReady := make(chan struct{}, 1)
	stopWatch := make(chan struct{})
	go func() {
		ticker := time.NewTicker(25 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-stopWatch:
				return
			case <-ctx.Done():
				return
			case <-ticker.C:
				if gate.hadActivity.Load() {
					last := gate.lastActivity.Load()
					if last > 0 && time.Since(time.Unix(0, last)) >= acpLoadReplayIdleGap {
						select {
						case idleReady <- struct{}{}:
						default:
						}
						return
					}
				}
			}
		}
	}()

	select {
	case res := <-done:
		close(stopWatch)
		removeGate()
		if res.err != nil {
			return acpSessionState{}, res.err
		}
		var st acpSessionState
		if len(res.raw) > 0 {
			_ = json.Unmarshal(res.raw, &st)
		}
		if st.SessionID == "" {
			st.SessionID = sessionID
		}
		p.recordExtensionMeta(res.raw)
		return st, nil
	case <-idleReady:
		close(stopWatch)
		removeGate()
		gate.mu.Lock()
		opts := append([]acpConfigOption(nil), gate.configOptions...)
		modes := gate.modes
		gate.mu.Unlock()
		st := acpSessionState{
			SessionID:     sessionID,
			ConfigOptions: opts,
			Modes:         modes,
		}
		// Adopt late response if the agent eventually replies after replay idle.
		go func() {
			res := <-done
			if res.err == nil && len(res.raw) > 0 {
				var late acpSessionState
				if json.Unmarshal(res.raw, &late) == nil {
					if late.SessionID == "" {
						late.SessionID = sessionID
					}
					p.recordExtensionMeta(res.raw)
					p.recordOpenedSession(late)
				}
			}
		}()
		return st, nil
	case <-ctx.Done():
		close(stopWatch)
		removeGate()
		return acpSessionState{}, ctx.Err()
	}
}

// hasSession reports whether this process opened the session and did not
// close it.
func (p *acpProcess) hasSession(id string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	_, ok := p.states[id]
	return ok
}

func (p *acpProcess) defaultsOf(id string) acpSessionDefaults {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.defaults[id]
}

// closeSession forgets a session and, when the agent supports it, closes it
// in the background.
func (p *acpProcess) closeSession(id string) {
	if id == "" {
		return
	}
	p.mu.Lock()
	delete(p.states, id)
	delete(p.defaults, id)
	delete(p.thoughtSet, id)
	prevDetached := p.detached[id]
	delete(p.detached, id)
	delete(p.loading, id)
	p.mu.Unlock()
	if prevDetached != nil {
		prevDetached.close()
	}
	if p.clientFS != nil {
		p.clientFS.forgetSession(id)
	}
	if p.clientTerminals != nil {
		p.clientTerminals.releaseSession(id)
	}
	if !p.canClose() || !p.alive() {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), acpCloseTimeout)
		defer cancel()
		_ = p.call(ctx, "session/close", acpsdk.CloseSessionRequest{SessionId: acpsdk.SessionId(id)}, nil)
	}()
}

// stateOf returns a copy of what the agent last reported about a session.
func (p *acpProcess) stateOf(id string) acpSessionState {
	p.mu.Lock()
	defer p.mu.Unlock()
	st := p.states[id]
	if st == nil {
		return acpSessionState{SessionID: id}
	}
	out := *st
	out.ConfigOptions = append([]acpConfigOption(nil), st.ConfigOptions...)
	if st.Modes != nil {
		m := *st.Modes
		out.Modes = &m
	}
	if st.Models != nil {
		m := *st.Models
		out.Models = &m
	}
	return out
}

func (p *acpProcess) storeOptions(id string, opts []acpConfigOption) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if st := p.states[id]; st != nil && len(opts) > 0 {
		st.ConfigOptions = opts
	}
}

// optionOf returns the first select config option of a category (or,
// failing that, with that id).
func optionOf(opts []acpConfigOption, category string) (acpConfigOption, bool) {
	if i := optionIndex(opts, category); i >= 0 {
		return opts[i], true
	}
	return acpConfigOption{}, false
}

// optionIndex is the position of the select option of category: the one the
// agent puts in that category, or else the one whose id is its name.
func optionIndex(opts []acpConfigOption, category string) int {
	for i, o := range opts {
		if o.Category == category && (o.Type == "" || o.Type == "select") {
			return i
		}
	}
	for i, o := range opts {
		if o.ID == category && (o.Type == "" || o.Type == "select") {
			return i
		}
	}
	return -1
}

func (p *acpProcess) setOption(ctx context.Context, sessionID, configID, value string) error {
	var res acpSetConfigOptionResult
	req := acpsdk.SetSessionConfigOptionRequest{ValueId: &acpsdk.SetSessionConfigOptionValueId{SessionId: acpsdk.SessionId(sessionID), ConfigId: acpsdk.SessionConfigId(configID), Value: acpsdk.SessionConfigValueId(value)}}
	if err := p.call(ctx, "session/set_config_option", req, &res); err != nil {
		return err
	}
	p.storeOptions(sessionID, res.ConfigOptions)
	if extra := acpExtraConfigOptionsOf(res.ConfigOptions); len(extra) > 0 {
		recordACPConfigOptions(p.spec.name, extra)
	}
	return nil
}

// setOptionBool sets a boolean session config option (ACP v2).
func (p *acpProcess) setOptionBool(ctx context.Context, sessionID, configID string, value bool) error {
	var res acpSetConfigOptionResult
	req := map[string]any{
		"type":      "boolean",
		"sessionId": sessionID,
		"configId":  configID,
		"value":     value,
	}
	if err := p.call(ctx, "session/set_config_option", req, &res); err != nil {
		return err
	}
	p.storeOptions(sessionID, res.ConfigOptions)
	if extra := acpExtraConfigOptionsOf(res.ConfigOptions); len(extra) > 0 {
		recordACPConfigOptions(p.spec.name, extra)
	}
	return nil
}

// selectModel selects the model through the agent's model config option,
// else through session/set_model.
func (p *acpProcess) selectModel(ctx context.Context, sessionID, model string) error {
	st := p.stateOf(sessionID)
	if opt, ok := optionOf(st.ConfigOptions, "model"); ok {
		if opt.current() == model {
			// Already there, whether or not the agent lists it.
			return nil
		}
		values := opt.values()
		for _, v := range values {
			if v.Value == model {
				if opt.current() == model {
					return nil
				}
				return p.setOption(ctx, sessionID, opt.ID, model)
			}
		}
		return p.notOffered("model", model, valueIDs(values))
	}
	if st.Models != nil {
		if st.Models.CurrentModelID == model {
			return nil
		}
		var ids []string
		for _, m := range st.Models.AvailableModels {
			ids = append(ids, m.ModelID)
			if m.ModelID == model {
				if st.Models.CurrentModelID == model {
					return nil
				}
				if err := p.call(ctx, "session/set_model", acpSetModelParams{SessionID: sessionID, ModelID: model}, nil); err != nil {
					return err
				}
				p.mu.Lock()
				if s := p.states[sessionID]; s != nil && s.Models != nil {
					s.Models.CurrentModelID = model
				}
				p.mu.Unlock()
				return nil
			}
		}
		return p.notOffered("model", model, ids)
	}
	return &ACPError{Kind: ACPErrorSelect, Agent: p.spec.label(), Message: fmt.Sprintf("the agent offers no model selection; use the model %q to keep its own", acpDefaultModel)}
}

// selectMode selects the mode through the agent's mode config option, else
// through session/set_mode.
func (p *acpProcess) selectMode(ctx context.Context, sessionID, mode string) error {
	st := p.stateOf(sessionID)
	if opt, ok := optionOf(st.ConfigOptions, "mode"); ok {
		if opt.current() == mode {
			return nil
		}
		values := opt.values()
		for _, v := range values {
			if v.Value == mode {
				if opt.current() == mode {
					return nil
				}
				return p.setOption(ctx, sessionID, opt.ID, mode)
			}
		}
		return p.notOffered("mode", mode, valueIDs(values))
	}
	if st.Modes != nil {
		if st.Modes.CurrentModeID == mode {
			return nil
		}
		var ids []string
		for _, m := range st.Modes.AvailableModes {
			ids = append(ids, m.ID)
			if m.ID == mode {
				if st.Modes.CurrentModeID == mode {
					return nil
				}
				if err := p.call(ctx, "session/set_mode", acpsdk.SetSessionModeRequest{SessionId: acpsdk.SessionId(sessionID), ModeId: acpsdk.SessionModeId(mode)}, nil); err != nil {
					return err
				}
				p.mu.Lock()
				if s := p.states[sessionID]; s != nil && s.Modes != nil {
					s.Modes.CurrentModeID = mode
				}
				p.mu.Unlock()
				return nil
			}
		}
		return p.notOffered("mode", mode, ids)
	}
	return &ACPError{Kind: ACPErrorSelect, Agent: p.spec.label(), Message: fmt.Sprintf("the agent offers no modes, so acp.modes cannot select %q", mode)}
}

// hasOfferedMode reports whether the session currently advertises modeID.
func (p *acpProcess) hasOfferedMode(sessionID, modeID string) bool {
	if modeID == "" {
		return false
	}
	modes, _ := acpModesOf(p.stateOf(sessionID))
	for _, m := range modes {
		if m.ID == modeID {
			return true
		}
	}
	return false
}

// offeredModeMatching finds an offered mode ID matching hint (exact
// case-insensitive ID match first, then substring match on ID or Name).
func (p *acpProcess) offeredModeMatching(sessionID, hint string) string {
	hint = strings.ToLower(strings.TrimSpace(hint))
	if hint == "" {
		return ""
	}
	modes, _ := acpModesOf(p.stateOf(sessionID))
	for _, m := range modes {
		if strings.ToLower(m.ID) == hint {
			return m.ID
		}
	}
	for _, m := range modes {
		if strings.Contains(strings.ToLower(m.ID), hint) || strings.Contains(strings.ToLower(m.Name), hint) {
			return m.ID
		}
	}
	return ""
}

// offeredThought returns the agent's value for a reasoning level when its
// thought_level option offers it, else "".
func (p *acpProcess) offeredThought(sessionID, level string) string {
	level = strings.TrimSpace(level)
	if level == "" {
		return ""
	}
	opt, ok := optionOf(p.stateOf(sessionID).ConfigOptions, "thought_level")
	if !ok {
		return ""
	}
	for _, v := range opt.values() {
		if strings.EqualFold(v.Value, level) {
			return v.Value
		}
	}
	return ""
}

// selectThought selects a value of the agent's thought_level option.
func (p *acpProcess) selectThought(ctx context.Context, sessionID, value string) error {
	opt, ok := optionOf(p.stateOf(sessionID).ConfigOptions, "thought_level")
	if !ok || opt.current() == value {
		return nil
	}
	if err := p.setOption(ctx, sessionID, opt.ID, value); err != nil {
		return err
	}
	p.mu.Lock()
	p.thoughtSet[sessionID] = value
	p.mu.Unlock()
	return nil
}

// thoughtToUndo returns the session's starting reasoning level when a call
// before this one set another that still stands, else "".
func (p *acpProcess) thoughtToUndo(sessionID, initial string) string {
	p.mu.Lock()
	set := p.thoughtSet[sessionID]
	p.mu.Unlock()
	if set == "" || set == initial {
		return ""
	}
	opt, ok := optionOf(p.stateOf(sessionID).ConfigOptions, "thought_level")
	if !ok || opt.current() != set {
		// The agent moved it since: its own choice stands.
		return ""
	}
	return initial
}

func (p *acpProcess) notOffered(what, value string, offered []string) error {
	sort.Strings(offered)
	msg := fmt.Sprintf("the agent offers no %s %q", what, value)
	if len(offered) > 0 {
		msg += "; it offers: " + strings.Join(offered, ", ")
	}
	return &ACPError{Kind: ACPErrorSelect, Agent: p.spec.label(), Message: msg}
}

func valueIDs(values []acpConfigValue) []string {
	out := make([]string, 0, len(values))
	for _, v := range values {
		out = append(out, v.Value)
	}
	return out
}

// ACPModeOption describes one session mode offered by an ACP agent.
type ACPModeOption struct {
	ID          string `json:"id"`
	Name        string `json:"name,omitempty"`
	Description string `json:"description,omitempty"`
}

// ACPInspectResult is what a live ACP agent advertises from initialize + session/new:
// its models (with per-model thought_level options when supported), available modes,
// extra dynamic config options, and authentication methods.
type ACPInspectResult struct {
	Models        []ModelEntry          `json:"models"`
	Modes         []ACPModeOption       `json:"modes,omitempty"`
	ConfigOptions []ACPConfigOptionInfo `json:"config_options,omitempty"`
	AuthMethods   []string              `json:"auth_methods,omitempty"`
	CurrentModel  string                `json:"current_model,omitempty"`
	CurrentMode   string                `json:"current_mode,omitempty"`
	Commands      []ACPCommand          `json:"commands,omitempty"`
	Extensions    []string              `json:"extensions,omitempty"`
	Capabilities  map[string]bool       `json:"capabilities,omitempty"`
}

// acpThoughtProbeLimit bounds how many models InspectACP switches through when
// reading per-model thought_level config options, so an agent advertising a huge
// catalog cannot stall model discovery.
const (
	acpThoughtProbeLimit   = 32
	acpThoughtProbeTimeout = 15 * time.Second
)

func acpThoughtLevels(opts []acpConfigOption) ([]string, string) {
	opt, ok := optionOf(opts, "thought_level")
	if !ok {
		return nil, ""
	}
	values := opt.values()
	if len(values) == 0 {
		return nil, ""
	}
	levels := make([]string, 0, len(values))
	seen := make(map[string]bool, len(values))
	for _, v := range values {
		id := strings.TrimSpace(v.Value)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		levels = append(levels, id)
	}
	return levels, strings.TrimSpace(opt.current())
}

func acpModesOf(st acpSessionState) ([]ACPModeOption, string) {
	descByID := map[string]acpMode{}
	if st.Modes != nil {
		for _, m := range st.Modes.AvailableModes {
			if m.ID != "" {
				descByID[m.ID] = m
			}
		}
	}
	var out []ACPModeOption
	seen := map[string]bool{}
	add := func(id, name, desc string) {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			return
		}
		seen[id] = true
		if fallback, ok := descByID[id]; ok {
			if name == "" {
				name = fallback.Name
			}
			if desc == "" {
				desc = fallback.Description
			}
		}
		if name == "" {
			name = id
		}
		out = append(out, ACPModeOption{ID: id, Name: name, Description: desc})
	}
	current := ""
	if opt, ok := optionOf(st.ConfigOptions, "mode"); ok {
		current = opt.current()
		for _, v := range opt.values() {
			add(v.Value, v.Name, v.Description)
		}
	}
	if st.Modes != nil {
		if current == "" {
			current = st.Modes.CurrentModeID
		}
		for _, m := range st.Modes.AvailableModes {
			add(m.ID, m.Name, m.Description)
		}
	}
	return out, current
}

// InspectACP opens a temporary session on the ACP agent and returns its models
// (including per-model thought_level options), available modes, and auth methods.
func InspectACP(ctx context.Context, in ProviderInput) (*ACPInspectResult, error) {
	spec, err := resolveACPSpec(in, "", "")
	if err != nil {
		return nil, err
	}
	entry, release, err := acpAgents.acquire(ctx, spec)
	if err != nil {
		return nil, err
	}
	defer release()
	proc := entry.proc
	cwd := spec.sessionCWD
	if abs, err := filepath.Abs(cwd); err == nil {
		cwd = abs
	}
	sessionID, err := proc.newSession(ctx, cwd, nil)
	if err != nil {
		return nil, err
	}
	defer proc.closeSession(sessionID)

	st := proc.stateOf(sessionID)
	modes, currentMode := acpModesOf(st)
	var authMethods []string
	for _, m := range proc.init.AuthMethods {
		if id := acpAuthMethodID(m); id != "" {
			authMethods = append(authMethods, id)
		}
	}

	initLevels, initDefault := acpThoughtLevels(st.ConfigOptions)
	out := []ModelEntry{{
		ID:               acpDefaultModel,
		Name:             "the agent's own model",
		ReasoningLevels:  initLevels,
		DefaultReasoning: initDefault,
	}}
	seen := map[string]bool{acpDefaultModel: true}
	currentModel := ""

	if modelOpt, ok := optionOf(st.ConfigOptions, "model"); ok {
		currentModel = modelOpt.current()
		values := modelOpt.values()
		probeCtx, cancelProbe := context.WithTimeout(ctx, acpThoughtProbeTimeout)
		defer cancelProbe()
		probed := 0
		for _, v := range values {
			if v.Value == "" || seen[v.Value] {
				continue
			}
			seen[v.Value] = true
			item := ModelEntry{ID: v.Value, Name: v.Name}
			switch {
			case v.Value == currentModel:
				item.ReasoningLevels = initLevels
				item.DefaultReasoning = initDefault
			case probed < acpThoughtProbeLimit && probeCtx.Err() == nil:
				probed++
				if err := proc.setOption(probeCtx, sessionID, modelOpt.ID, v.Value); err == nil {
					item.ReasoningLevels, item.DefaultReasoning = acpThoughtLevels(proc.stateOf(sessionID).ConfigOptions)
				}
			}
			out = append(out, item)
		}
	} else if st.Models != nil {
		currentModel = st.Models.CurrentModelID
		for _, m := range st.Models.AvailableModels {
			if m.ModelID == "" || seen[m.ModelID] {
				continue
			}
			seen[m.ModelID] = true
			out = append(out, ModelEntry{
				ID:               m.ModelID,
				Name:             m.Name,
				ReasoningLevels:  initLevels,
				DefaultReasoning: initDefault,
			})
		}
	}

	var extNames []string
	for _, ext := range proc.exts {
		extNames = append(extNames, ext.Name())
	}
	proc.mu.Lock()
	cmds := append([]ACPCommand(nil), proc.commands...)
	proc.mu.Unlock()

	return &ACPInspectResult{
		Models:        out,
		Modes:         modes,
		ConfigOptions: acpExtraConfigOptionsOf(st.ConfigOptions),
		AuthMethods:   authMethods,
		CurrentModel:  currentModel,
		CurrentMode:   currentMode,
		Commands:      cmds,
		Extensions:    extNames,
		Capabilities: map[string]bool{
			"resume":                proc.caps.resume,
			"load":                  proc.caps.load,
			"fork":                  proc.caps.fork,
			"close":                 proc.caps.close,
			"list":                  proc.caps.list,
			"delete":                proc.caps.delete,
			"stdioMCP":              proc.caps.stdioMCP || proc.acceptsUnadvertisedStdioMCP(),
			"httpMCP":               proc.caps.httpMCP || proc.acceptsUnadvertisedHTTPMCP(),
			"sseMCP":                proc.caps.sseMCP,
			"acpMCP":                proc.caps.acpMCP,
			"embeddedContext":       proc.caps.embeddedContext,
			"additionalDirectories": proc.caps.additionalDirs,
			"image":                 proc.caps.image,
			"audio":                 proc.caps.audio,
			"promptSteering":        proc.supportsPromptSteering(),
		},
	}, nil
}

// listSessions queries the ACP agent for existing external sessions via
// standard ACP session/list (with optional cwd filter and pagination cursor).
func (p *acpProcess) listSessions(ctx context.Context, cwd, cursor string) (*ACPListSessionsResult, error) {
	req := map[string]any{}
	if strings.TrimSpace(cwd) != "" {
		req["cwd"] = strings.TrimSpace(cwd)
	}
	if strings.TrimSpace(cursor) != "" {
		req["cursor"] = strings.TrimSpace(cursor)
	}
	var res ACPListSessionsResult
	if err := p.call(ctx, "session/list", req, &res); err != nil {
		return nil, err
	}
	if res.Sessions == nil {
		res.Sessions = []ACPSessionInfo{}
	}
	return &res, nil
}

// deleteSession deletes an external session on the ACP agent via standard ACP
// session/delete and forgets any local state associated with it.
func (p *acpProcess) deleteSession(ctx context.Context, sessionID string) error {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return errors.New("empty session id")
	}
	if err := p.call(ctx, "session/delete", map[string]any{"sessionId": sessionID}, nil); err != nil {
		return err
	}
	p.mu.Lock()
	delete(p.states, sessionID)
	delete(p.defaults, sessionID)
	delete(p.thoughtSet, sessionID)
	prevDetached := p.detached[sessionID]
	delete(p.detached, sessionID)
	delete(p.loading, sessionID)
	p.mu.Unlock()
	if prevDetached != nil {
		prevDetached.close()
	}
	if p.clientFS != nil {
		p.clientFS.forgetSession(sessionID)
	}
	if p.clientTerminals != nil {
		p.clientTerminals.releaseSession(sessionID)
	}
	return nil
}

// ListACPSessions lists external sessions managed by an ACP provider via
// session/list, reusing its pooled agent process when already running.
func ListACPSessions(ctx context.Context, in ProviderInput, cwd, cursor string) (*ACPListSessionsResult, bool, error) {
	spec, err := resolveACPSpec(in, cwd, "")
	if err != nil {
		return nil, false, err
	}
	entry, release, err := acpAgents.acquire(ctx, spec)
	if err != nil {
		return nil, false, err
	}
	defer release()
	res, err := entry.proc.listSessions(ctx, cwd, cursor)
	if err != nil {
		return nil, entry.proc.caps.delete, err
	}
	return res, entry.proc.caps.delete, nil
}

// DeleteACPSession deletes an external session on an ACP provider via
// session/delete.
func DeleteACPSession(ctx context.Context, in ProviderInput, sessionID string) error {
	spec, err := resolveACPSpec(in, "", "")
	if err != nil {
		return err
	}
	entry, release, err := acpAgents.acquire(ctx, spec)
	if err != nil {
		return err
	}
	defer release()
	return entry.proc.deleteSession(ctx, sessionID)
}

// listACPModels lists what an acp row can serve: default (the agent's own
// model) and every model the agent offers in a new session, along with each
// model's advertised thought_level options.
func listACPModels(ctx context.Context, in ProviderInput) ([]ModelEntry, error) {
	res, err := InspectACP(ctx, in)
	if err != nil {
		return nil, err
	}
	return res.Models, nil
}
