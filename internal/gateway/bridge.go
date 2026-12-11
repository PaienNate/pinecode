package gateway

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"
)

const (
	defaultStreamFlushInterval = 900 * time.Millisecond
	turnIdleTimeout            = 30 * time.Minute
)

type activeTurn struct {
	mu               sync.Mutex
	channelID        string
	sessionID        string
	reply            ReplyContext
	platform         Platform
	permissionPolicy string
	streamPreview    bool

	text        strings.Builder
	stepText    strings.Builder
	toolStatus  string
	previewRef  *MessageRef
	previewCard bool
	lastFlush   time.Time
	startedAt   time.Time
	dirty       bool
	finished    bool
}

type pendingPermUI struct {
	request   PermissionPrompt
	channelID string
	platform  Platform
	reply     ReplyContext
	ref       MessageRef
	isCard    bool
}

type eventBridge struct {
	manager *Manager
	logger  *slog.Logger

	mu           sync.Mutex
	turns        map[string]*activeTurn    // keyed by sessionID
	pendingPerms map[string]*pendingPermUI // keyed by requestID

	flushInterval time.Duration
	cancel        context.CancelFunc
	done          chan struct{}
}

func newEventBridge(m *Manager, logger *slog.Logger) *eventBridge {
	return &eventBridge{
		manager:       m,
		logger:        logger,
		turns:         make(map[string]*activeTurn),
		pendingPerms:  make(map[string]*pendingPermUI),
		flushInterval: defaultStreamFlushInterval,
	}
}

func (b *eventBridge) start(ctx context.Context) {
	b.mu.Lock()
	if b.cancel != nil {
		b.mu.Unlock()
		return
	}
	runCtx, cancel := context.WithCancel(ctx)
	b.cancel = cancel
	b.done = make(chan struct{})
	b.mu.Unlock()

	go b.loop(runCtx)
}

func (b *eventBridge) stop() {
	b.mu.Lock()
	cancel := b.cancel
	done := b.done
	b.cancel = nil
	b.mu.Unlock()
	if cancel != nil {
		cancel()
		<-done
	}
}

func (b *eventBridge) attachTurn(turn *activeTurn) {
	turn.startedAt = time.Now()
	b.mu.Lock()
	b.turns[turn.sessionID] = turn
	b.mu.Unlock()
}

func (b *eventBridge) detachTurn(sessionID string, expected *activeTurn) {
	b.mu.Lock()
	if cur, ok := b.turns[sessionID]; ok && (expected == nil || cur == expected) {
		delete(b.turns, sessionID)
	}
	b.mu.Unlock()
}

func (b *eventBridge) getTurn(sessionID string) *activeTurn {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.turns[sessionID]
}

func (b *eventBridge) loop(ctx context.Context) {
	defer close(b.done)
	ticker := time.NewTicker(b.flushInterval)
	defer ticker.Stop()

	for {
		if ctx.Err() != nil {
			return
		}
		events, unsub := b.manager.backend.SubscribeEvents()
		closed := b.consumeStream(ctx, events, ticker.C)
		unsub()
		if !closed || ctx.Err() != nil {
			return
		}
		// Re-subscribe after a brief pause if the hub closed our channel.
		select {
		case <-ctx.Done():
			return
		case <-time.After(100 * time.Millisecond):
		}
	}
}

func (b *eventBridge) consumeStream(ctx context.Context, events <-chan map[string]any, ticks <-chan time.Time) bool {
	for {
		select {
		case <-ctx.Done():
			return false
		case ev, ok := <-events:
			if !ok {
				return true
			}
			b.handleEvent(ctx, ev)
		case <-ticks:
			b.flushAllPreviews(ctx)
		}
	}
}

func (b *eventBridge) handleEvent(ctx context.Context, ev map[string]any) {
	evType, _ := ev["type"].(string)
	data, _ := ev["data"].(map[string]any)
	if evType == "" || data == nil {
		return
	}

	switch evType {
	case "permission.asked":
		b.handlePermissionAsked(ctx, data)
	case "permission.replied":
		b.handlePermissionReplied(ctx, data)
	case "session.step.started":
		sid := stringField(data, "sessionID")
		if turn := b.getTurn(sid); turn != nil {
			turn.mu.Lock()
			turn.stepText.Reset()
			turn.mu.Unlock()
		}
	case "session.text.delta":
		sid := stringField(data, "sessionID")
		delta := stringField(data, "delta")
		if delta == "" {
			return
		}
		if turn := b.getTurn(sid); turn != nil {
			turn.mu.Lock()
			if !turn.finished {
				turn.stepText.WriteString(delta)
				turn.dirty = true
			}
			turn.mu.Unlock()
		}
	case "session.text.ended":
		sid := stringField(data, "sessionID")
		finalText := stringField(data, "text")
		if turn := b.getTurn(sid); turn != nil {
			turn.mu.Lock()
			if !turn.finished {
				if finalText != "" {
					turn.stepText.Reset()
					turn.stepText.WriteString(finalText)
				}
				if piece := strings.TrimSpace(turn.stepText.String()); piece != "" {
					if turn.text.Len() > 0 {
						turn.text.WriteString("\n\n")
					}
					turn.text.WriteString(piece)
				}
				turn.stepText.Reset()
				turn.dirty = true
			}
			turn.mu.Unlock()
		}
	case "session.tool.called", "session.tool.progress":
		sid := stringField(data, "sessionID")
		toolName := stringField(data, "name")
		if toolName == "" {
			toolName = stringField(data, "tool")
		}
		title := stringField(data, "title")
		if turn := b.getTurn(sid); turn != nil && toolName != "" {
			status := "正在调用工具：" + toolName
			if title != "" {
				status = status + " · " + title
			}
			turn.mu.Lock()
			if !turn.finished {
				turn.toolStatus = status
				turn.dirty = true
			}
			turn.mu.Unlock()
		}
	case "session.tool.success", "session.tool.failed":
		sid := stringField(data, "sessionID")
		if turn := b.getTurn(sid); turn != nil {
			turn.mu.Lock()
			if !turn.finished {
				turn.toolStatus = ""
				turn.dirty = true
			}
			turn.mu.Unlock()
		}
	case "session.execution.succeeded", "session.execution.failed", "session.execution.cancelled":
		sid := stringField(data, "sessionID")
		if turn := b.getTurn(sid); turn != nil {
			b.finishTurn(ctx, turn, evType, data)
		}
	}
}

func (b *eventBridge) flushAllPreviews(ctx context.Context) {
	b.mu.Lock()
	snapshot := make([]*activeTurn, 0, len(b.turns))
	now := time.Now()
	for sid, turn := range b.turns {
		if now.Sub(turn.startedAt) > turnIdleTimeout {
			delete(b.turns, sid)
			continue
		}
		snapshot = append(snapshot, turn)
	}
	b.mu.Unlock()

	for _, turn := range snapshot {
		b.flushPreview(ctx, turn)
	}
}

func (b *eventBridge) flushPreview(ctx context.Context, turn *activeTurn) {
	turn.mu.Lock()
	if turn.finished || !turn.streamPreview || !turn.dirty {
		turn.mu.Unlock()
		return
	}
	if time.Since(turn.lastFlush) < b.flushInterval {
		turn.mu.Unlock()
		return
	}
	body := renderTurnPreview(turn)
	if body == "" {
		turn.mu.Unlock()
		return
	}
	existingRef := turn.previewRef
	isCard := turn.previewCard
	turn.dirty = false
	turn.lastFlush = time.Now()
	turn.mu.Unlock()

	sendCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	if cs, ok := turn.platform.(CardSender); ok {
		card := Card{
			Title:  "PineCode 思考中...",
			Header: "blue",
			Body:   body,
			Footer: "会话 " + shortID(turn.sessionID),
		}
		if existingRef == nil {
			ref, err := cs.SendCard(sendCtx, turn.reply, card)
			if err != nil {
				b.logger.WarnContext(sendCtx, "gateway send preview card failed", "channel", turn.channelID, "err", err)
				return
			}
			turn.mu.Lock()
			turn.previewRef = &ref
			turn.previewCard = true
			turn.mu.Unlock()
			return
		}
		if isCard {
			if err := cs.UpdateCard(sendCtx, *existingRef, card); err != nil {
				b.logger.WarnContext(sendCtx, "gateway update preview card failed", "channel", turn.channelID, "err", err)
			}
			return
		}
	}

	if upd, ok := turn.platform.(MessageUpdater); ok {
		out := OutgoingMessage{Text: body, Markdown: true}
		if existingRef == nil {
			ref, err := turn.platform.Reply(sendCtx, turn.reply, out)
			if err != nil {
				b.logger.WarnContext(sendCtx, "gateway send preview message failed", "channel", turn.channelID, "err", err)
				return
			}
			turn.mu.Lock()
			turn.previewRef = &ref
			turn.previewCard = false
			turn.mu.Unlock()
			return
		}
		if err := upd.UpdateMessage(sendCtx, *existingRef, out); err != nil {
			b.logger.WarnContext(sendCtx, "gateway update preview message failed", "channel", turn.channelID, "err", err)
		}
	}
}

func (b *eventBridge) finishTurn(ctx context.Context, turn *activeTurn, evType string, data map[string]any) {
	turn.mu.Lock()
	if turn.finished {
		turn.mu.Unlock()
		return
	}
	turn.finished = true
	if leftover := strings.TrimSpace(turn.stepText.String()); leftover != "" {
		if turn.text.Len() > 0 {
			turn.text.WriteString("\n\n")
		}
		turn.text.WriteString(leftover)
		turn.stepText.Reset()
	}
	finalText := strings.TrimSpace(turn.text.String())
	previewRef := turn.previewRef
	previewCard := turn.previewCard
	elapsed := time.Since(turn.startedAt).Round(100 * time.Millisecond)
	turn.mu.Unlock()

	b.detachTurn(turn.sessionID, turn)

	header := "green"
	title := "PineCode"
	switch evType {
	case "session.execution.failed":
		header = "red"
		title = "PineCode 执行失败"
		errMsg := extractEventError(data)
		if errMsg == "" {
			errMsg = "执行过程中发生错误，请在 Web UI 查看详情。"
		}
		if finalText != "" {
			finalText += "\n\n---\n错误：" + errMsg
		} else {
			finalText = "执行失败：" + errMsg
		}
	case "session.execution.cancelled":
		header = "grey"
		title = "PineCode 已中止"
		if finalText == "" {
			finalText = "当前回合已中止。"
		} else {
			finalText += "\n\n（已中止）"
		}
	default:
		if finalText == "" {
			finalText = "已完成（无文本输出）。"
		}
	}

	chunks := SplitMessage(finalText, DefaultMaxChunkRunes)
	if len(chunks) == 0 {
		return
	}

	sendCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()

	// If a preview card/message already exists, update it with the first chunk.
	startIdx := 0
	if previewRef != nil {
		if previewCard {
			if cs, ok := turn.platform.(CardSender); ok {
				card := Card{
					Title:  title,
					Header: header,
					Body:   chunks[0],
					Footer: fmt.Sprintf("会话 %s · 耗时 %s", shortID(turn.sessionID), elapsed),
				}
				if err := cs.UpdateCard(sendCtx, *previewRef, card); err == nil {
					startIdx = 1
				} else {
					b.logger.WarnContext(sendCtx, "gateway finalize card failed, falling back to reply", "channel", turn.channelID, "err", err)
				}
			}
		} else if upd, ok := turn.platform.(MessageUpdater); ok {
			if err := upd.UpdateMessage(sendCtx, *previewRef, OutgoingMessage{Text: chunks[0], Markdown: true}); err == nil {
				startIdx = 1
			}
		}
	}

	for i := startIdx; i < len(chunks); i++ {
		if _, err := turn.platform.Reply(sendCtx, turn.reply, OutgoingMessage{
			Text:     chunks[i],
			Markdown: true,
			Title:    title,
		}); err != nil {
			b.logger.WarnContext(sendCtx, "gateway send final chunk failed", "channel", turn.channelID, "chunk", i, "err", err)
			break
		}
	}
}

func (b *eventBridge) handlePermissionAsked(ctx context.Context, data map[string]any) {
	req := PermissionPrompt{
		ID:        stringField(data, "id"),
		SessionID: stringField(data, "sessionID"),
		Action:    stringField(data, "action"),
		Resources: stringSliceField(data, "resources"),
		Message:   stringField(data, "message"),
	}
	if req.ID == "" || req.SessionID == "" {
		return
	}

	turn := b.getTurn(req.SessionID)
	if turn == nil {
		// Only intercept permission prompts for sessions currently driven by an active IM turn.
		return
	}

	if turn.permissionPolicy == PermPolicyAuto {
		go func() {
			replyCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
			defer cancel()
			if err := b.manager.backend.ReplyPermission(replyCtx, req.SessionID, req.ID, "once"); err != nil {
				b.logger.WarnContext(replyCtx, "gateway auto-approve permission failed", "session", req.SessionID, "req", req.ID, "err", err)
			}
		}()
		return
	}

	go func() {
		sendCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()

		var (
			ref    MessageRef
			isCard bool
			err    error
		)
		if cs, ok := turn.platform.(CardSender); ok {
			ref, err = cs.SendCard(sendCtx, turn.reply, BuildPermissionCard(req))
			isCard = true
		} else {
			ref, err = turn.platform.Reply(sendCtx, turn.reply, OutgoingMessage{
				Text:     FormatPermissionText(req),
				Markdown: false,
				Title:    "权限确认",
			})
		}
		if err != nil {
			b.logger.WarnContext(sendCtx, "gateway deliver permission prompt failed", "channel", turn.channelID, "req", req.ID, "err", err)
			return
		}
		b.mu.Lock()
		b.pendingPerms[req.ID] = &pendingPermUI{
			request:   req,
			channelID: turn.channelID,
			platform:  turn.platform,
			reply:     turn.reply.Clone(),
			ref:       ref,
			isCard:    isCard,
		}
		b.mu.Unlock()
	}()
}

func (b *eventBridge) handlePermissionReplied(ctx context.Context, data map[string]any) {
	reqID := stringField(data, "requestID")
	decision := stringField(data, "reply")
	if reqID == "" {
		return
	}
	b.mu.Lock()
	ui, ok := b.pendingPerms[reqID]
	if ok {
		delete(b.pendingPerms, reqID)
	}
	b.mu.Unlock()
	if !ok {
		return
	}

	go func() {
		sendCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		if ui.isCard {
			if cs, ok := ui.platform.(CardSender); ok {
				card := BuildSettledPermissionCard(ui.request, decision, "")
				if err := cs.UpdateCard(sendCtx, ui.ref, card); err != nil {
					b.logger.WarnContext(sendCtx, "gateway update settled permission card failed", "channel", ui.channelID, "req", reqID, "err", err)
				}
				return
			}
		}
		if upd, ok := ui.platform.(MessageUpdater); ok && ui.ref.MessageID != "" {
			_ = upd.UpdateMessage(sendCtx, ui.ref, OutgoingMessage{
				Text: fmt.Sprintf("【权限已处理】%s：%s", ui.request.Action, permissionDecisionLabel(decision)),
			})
		}
	}()
}

func renderTurnPreview(turn *activeTurn) string {
	var b strings.Builder
	if turn.text.Len() > 0 {
		b.WriteString(turn.text.String())
	}
	if turn.stepText.Len() > 0 {
		if b.Len() > 0 {
			b.WriteString("\n\n")
		}
		b.WriteString(turn.stepText.String())
	}
	if turn.toolStatus != "" {
		if b.Len() > 0 {
			b.WriteString("\n\n")
		}
		b.WriteString("> ")
		b.WriteString(turn.toolStatus)
	}
	out := strings.TrimSpace(b.String())
	if runes := []rune(out); len(runes) > DefaultMaxChunkRunes {
		out = string(runes[:DefaultMaxChunkRunes]) + "\n..."
	}
	return out
}

func stringField(m map[string]any, key string) string {
	raw, ok := m[key]
	if !ok || raw == nil {
		return ""
	}
	s, _ := raw.(string)
	return s
}

func stringSliceField(m map[string]any, key string) []string {
	raw, ok := m[key]
	if !ok || raw == nil {
		return nil
	}
	switch v := raw.(type) {
	case []string:
		return v
	case []any:
		out := make([]string, 0, len(v))
		for _, item := range v {
			if s, ok := item.(string); ok {
				out = append(out, s)
			}
		}
		return out
	default:
		return nil
	}
}

func extractEventError(data map[string]any) string {
	if s := stringField(data, "message"); s != "" {
		return s
	}
	if raw, ok := data["error"]; ok && raw != nil {
		switch v := raw.(type) {
		case string:
			return v
		case map[string]any:
			if msg := stringField(v, "message"); msg != "" {
				return msg
			}
		}
	}
	return ""
}
