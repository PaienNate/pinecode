package gateway

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// parseQuickPermissionDecision maps short user replies to a permission decision
// only when the current session has a pending permission request.
func parseQuickPermissionDecision(text string) (string, bool) {
	norm := strings.ToLower(strings.TrimSpace(text))
	switch norm {
	case "1", "y", "yes", "ok", "允许", "同意", "允许一次", "/approve", "/allow", "/once":
		return "once", true
	case "2", "always", "始终", "始终允许", "总是允许", "/always":
		return "always", true
	case "3", "n", "no", "deny", "reject", "拒绝", "/deny", "/reject":
		return "reject", true
	default:
		return "", false
	}
}

// parsePermissionActionValue parses button payloads encoded as "perm:<sessionID>:<requestID>:<decision>".
func parsePermissionActionValue(value string) (sessionID, requestID, decision string, ok bool) {
	parts := strings.Split(strings.TrimSpace(value), ":")
	if len(parts) != 4 || parts[0] != "perm" {
		return "", "", "", false
	}
	switch parts[3] {
	case "once", "always", "reject":
	default:
		return "", "", "", false
	}
	if parts[1] == "" || parts[2] == "" {
		return "", "", "", false
	}
	return parts[1], parts[2], parts[3], true
}

func (m *Manager) tryHandleCommand(ctx context.Context, runner *channelRunner, msg *IncomingMessage, binding *Binding) (bool, string) {
	text := strings.TrimSpace(msg.Text)
	if text == "" {
		return false, ""
	}

	// Quick permission reply takes priority when this session actually has a waiting permission request.
	if binding != nil && binding.SessionID != "" {
		pending := m.backend.PendingPermissions(binding.SessionID)
		if len(pending) > 0 {
			if decision, ok := parseQuickPermissionDecision(text); ok {
				req := pending[0]
				if err := m.backend.ReplyPermission(ctx, binding.SessionID, req.ID, decision); err != nil {
					return true, fmt.Sprintf("权限回复失败：%v", err)
				}
				return true, fmt.Sprintf("已%s：%s", permissionDecisionLabel(decision), req.Action)
			}
		}
	}

	if !strings.HasPrefix(text, "/") {
		return false, ""
	}
	fields := strings.Fields(text)
	if len(fields) == 0 {
		return false, ""
	}
	cmd := strings.ToLower(fields[0])
	// Strip optional @bot suffix in commands like /new@mybot.
	if at := strings.IndexByte(cmd, '@'); at > 0 {
		cmd = cmd[:at]
	}
	arg := strings.TrimSpace(strings.TrimPrefix(text, fields[0]))

	switch cmd {
	case "/help":
		return true, formatHelpText()
	case "/status":
		return true, m.cmdStatus(ctx, runner.config(), binding)
	case "/new":
		return true, m.cmdNew(ctx, runner.config(), msg, binding, arg)
	case "/sessions":
		return true, m.cmdSessions(ctx, runner.config(), binding)
	case "/use":
		return true, m.cmdUse(ctx, runner.config(), msg, binding, arg)
	case "/dir":
		return true, m.cmdDir(ctx, runner.config(), msg, binding, arg)
	case "/model":
		return true, m.cmdModel(ctx, runner.config(), msg, binding, arg)
	case "/perm":
		return true, m.cmdPerm(runner.config(), msg, binding, arg)
	case "/stop":
		return true, m.cmdStop(ctx, binding)
	case "/approve", "/allow", "/once", "/always", "/deny", "/reject":
		return true, "当前没有待审批的权限请求。"
	default:
		// Let non-gateway slash commands pass through to PineCode's own session prompt/commands.
		return false, ""
	}
}

func formatHelpText() string {
	return strings.TrimSpace(`可用网关指令：
- /new [目录]：开启新会话（旧会话保留在 Web UI）
- /sessions：查看当前目录最近 10 条会话
- /use <序号或会话ID>：切换到指定会话继续对话
- /dir <绝对路径>：切换工作目录并开启新会话
- /model [provider/model]：查看或切换当前会话模型
- /perm [ask|auto]：查看或切换本聊天的权限审批策略
- /stop：中止当前正在执行的回合
- /status：查看当前绑定会话与通道状态
- /approve /always /deny（或回复 1/2/3）：快速审批权限请求`)
}

func (m *Manager) cmdStatus(ctx context.Context, cfg ChannelConfig, binding *Binding) string {
	dir := m.effectiveDir(cfg, binding)
	policy := effectivePermissionPolicy(cfg, binding)
	var b strings.Builder
	b.WriteString("【PineCode 网关状态】\n")
	b.WriteString("通道：")
	b.WriteString(cfg.Name)
	b.WriteString(" (")
	b.WriteString(cfg.Platform)
	b.WriteString(")\n")
	b.WriteString("工作目录：")
	b.WriteString(dir)
	b.WriteByte('\n')
	b.WriteString("权限策略：")
	b.WriteString(policy)
	b.WriteByte('\n')
	if binding == nil || binding.SessionID == "" {
		b.WriteString("当前会话：未绑定（发送任意消息将自动创建）")
		return b.String()
	}
	b.WriteString("当前会话：")
	b.WriteString(binding.SessionID)
	if summary, ok, err := m.backend.GetSession(ctx, binding.SessionID); err == nil && ok {
		if summary.Title != "" {
			b.WriteString("（")
			b.WriteString(summary.Title)
			b.WriteString("）")
		}
		if summary.Model != "" {
			b.WriteString("\n当前模型：")
			b.WriteString(summary.Model)
		}
	}
	if pending := m.backend.PendingPermissions(binding.SessionID); len(pending) > 0 {
		fmt.Fprintf(&b, "\n待审批权限：%d 项（可回复 1 允许 / 2 始终 / 3 拒绝）", len(pending))
	}
	return b.String()
}

func (m *Manager) cmdNew(ctx context.Context, cfg ChannelConfig, msg *IncomingMessage, binding *Binding, arg string) string {
	dir := m.effectiveDir(cfg, binding)
	if arg != "" {
		resolved, err := resolveValidDirectory(arg)
		if err != nil {
			return fmt.Sprintf("目录无效：%v", err)
		}
		dir = resolved
	}
	title := defaultSessionTitle(cfg, msg)
	summary, err := m.backend.CreateSession(ctx, dir, title, cfg.DefaultModel)
	if err != nil {
		return fmt.Sprintf("创建新会话失败：%v", err)
	}
	updated := nextBinding(cfg.ID, msg, binding, summary.ID, summary.Directory)
	if err := m.store.UpsertBinding(&updated); err != nil {
		return fmt.Sprintf("保存会话绑定失败：%v", err)
	}
	return fmt.Sprintf("已开启新会话 `%s`\n工作目录：%s", summary.ID, summary.Directory)
}

func (m *Manager) cmdSessions(ctx context.Context, cfg ChannelConfig, binding *Binding) string {
	dir := m.effectiveDir(cfg, binding)
	sessions, err := m.backend.ListSessions(ctx, dir, 10)
	if err != nil {
		return fmt.Sprintf("获取会话列表失败：%v", err)
	}
	if len(sessions) == 0 {
		return fmt.Sprintf("目录 `%s` 下暂无会话，直接发消息即可新建。", dir)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "目录 `%s` 最近会话（使用 `/use 序号` 切换）：\n", dir)
	for i, s := range sessions {
		mark := ""
		if binding != nil && binding.SessionID == s.ID {
			mark = " [当前]"
		}
		title := strings.TrimSpace(s.Title)
		if title == "" {
			title = "未命名会话"
		}
		fmt.Fprintf(&b, "%d. `%s` %s%s\n", i+1, s.ID, title, mark)
	}
	return strings.TrimSpace(b.String())
}

func (m *Manager) cmdUse(ctx context.Context, cfg ChannelConfig, msg *IncomingMessage, binding *Binding, arg string) string {
	if arg == "" {
		return "用法：`/use <序号或会话ID>`，可先用 `/sessions` 查看列表。"
	}
	targetID := arg
	if idx, err := strconv.Atoi(arg); err == nil && idx >= 1 {
		sessions, listErr := m.backend.ListSessions(ctx, m.effectiveDir(cfg, binding), 20)
		if listErr != nil {
			return fmt.Sprintf("获取会话列表失败：%v", listErr)
		}
		if idx > len(sessions) {
			return fmt.Sprintf("序号超出范围（共 %d 条会话）。", len(sessions))
		}
		targetID = sessions[idx-1].ID
	}
	summary, ok, err := m.backend.GetSession(ctx, targetID)
	if err != nil {
		return fmt.Sprintf("查询会话失败：%v", err)
	}
	if !ok {
		return fmt.Sprintf("未找到会话 `%s`。", targetID)
	}
	updated := nextBinding(cfg.ID, msg, binding, summary.ID, summary.Directory)
	if err := m.store.UpsertBinding(&updated); err != nil {
		return fmt.Sprintf("切换会话绑定失败：%v", err)
	}
	title := summary.Title
	if title == "" {
		title = summary.ID
	}
	return fmt.Sprintf("已切换到会话 `%s`（%s）\n工作目录：%s", summary.ID, title, summary.Directory)
}

func (m *Manager) cmdDir(ctx context.Context, cfg ChannelConfig, msg *IncomingMessage, binding *Binding, arg string) string {
	if arg == "" {
		return fmt.Sprintf("当前工作目录：`%s`\n切换用法：`/dir /path/to/project`", m.effectiveDir(cfg, binding))
	}
	return m.cmdNew(ctx, cfg, msg, binding, arg)
}

func (m *Manager) cmdModel(ctx context.Context, cfg ChannelConfig, msg *IncomingMessage, binding *Binding, arg string) string {
	if arg == "" {
		models, err := m.backend.ListModels(ctx)
		if err != nil {
			return fmt.Sprintf("获取可用模型失败：%v", err)
		}
		var b strings.Builder
		if binding != nil && binding.SessionID != "" {
			if summary, ok, getErr := m.backend.GetSession(ctx, binding.SessionID); getErr == nil && ok && summary.Model != "" {
				fmt.Fprintf(&b, "当前会话模型：`%s`\n", summary.Model)
			}
		}
		if len(models) == 0 {
			b.WriteString("暂未配置可用模型，请先在 PineCode Web 设置页配置供应商。")
			return strings.TrimSpace(b.String())
		}
		b.WriteString("可用模型（使用 `/model provider/model` 切换）：\n")
		limit := min(len(models), 15)
		for i := range limit {
			opt := models[i]
			fmt.Fprintf(&b, "- `%s/%s`", opt.ProviderID, opt.ModelID)
			if opt.Label != "" && opt.Label != opt.ModelID {
				b.WriteString(" (" + opt.Label + ")")
			}
			b.WriteByte('\n')
		}
		if len(models) > limit {
			fmt.Fprintf(&b, "... 另有 %d 个模型，请在 Web 设置页查看完整列表。", len(models)-limit)
		}
		return strings.TrimSpace(b.String())
	}

	providerID, modelID, ok := strings.Cut(arg, "/")
	if !ok || strings.TrimSpace(providerID) == "" || strings.TrimSpace(modelID) == "" {
		return "格式错误，请使用 `/model <provider>/<model>`（例如 `/model openai/gpt-5`）。"
	}
	ensured, err := m.ensureBinding(ctx, cfg, msg, binding)
	if err != nil {
		return fmt.Sprintf("准备会话失败：%v", err)
	}
	if err := m.backend.SwitchModel(ctx, ensured.SessionID, strings.TrimSpace(providerID), strings.TrimSpace(modelID)); err != nil {
		return fmt.Sprintf("切换模型失败：%v", err)
	}
	return fmt.Sprintf("已将当前会话模型切换为 `%s/%s`。", strings.TrimSpace(providerID), strings.TrimSpace(modelID))
}

func (m *Manager) cmdPerm(cfg ChannelConfig, msg *IncomingMessage, binding *Binding, arg string) string {
	if arg == "" {
		return fmt.Sprintf("当前权限策略：`%s`（通道默认：`%s`）\n切换用法：`/perm ask` 或 `/perm auto`", effectivePermissionPolicy(cfg, binding), cfg.PermissionPolicy)
	}
	policy := strings.ToLower(strings.TrimSpace(arg))
	switch policy {
	case PermPolicyAsk, PermPolicyAuto:
	case "default", "reset":
		policy = ""
	default:
		return "无效策略，仅支持 `ask`（询问确认）、`auto`（自动放行）或 `reset`（恢复通道默认）。"
	}
	var updated Binding
	if binding != nil {
		updated = *binding
	} else {
		updated = Binding{
			ChannelID: cfg.ID,
			ScopeKey:  msg.ScopeKey,
			ChatID:    msg.ChatID,
			UserID:    msg.UserID,
			ChatTitle: msg.ChatTitle,
			Directory: m.effectiveDir(cfg, nil),
		}
	}
	updated.PermissionPolicyOverride = policy
	updated.LastActiveAt = time.Now().UnixMilli()
	if err := m.store.UpsertBinding(&updated); err != nil {
		return fmt.Sprintf("更新权限策略失败：%v", err)
	}
	if policy == "" {
		return fmt.Sprintf("已恢复使用通道默认权限策略：`%s`。", cfg.PermissionPolicy)
	}
	return fmt.Sprintf("已将当前聊天权限策略切换为：`%s`（仅对 IM 网关生效，不影响 Web UI 持久化规则）。", policy)
}

func (m *Manager) cmdStop(ctx context.Context, binding *Binding) string {
	if binding == nil || binding.SessionID == "" {
		return "当前没有绑定的活跃会话。"
	}
	if err := m.backend.InterruptSession(ctx, binding.SessionID); err != nil {
		return fmt.Sprintf("中止失败：%v", err)
	}
	return "已发送中止请求。"
}

func resolveValidDirectory(raw string) (string, error) {
	cleaned := strings.TrimSpace(raw)
	if strings.HasPrefix(cleaned, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			cleaned = filepath.Join(home, cleaned[2:])
		}
	}
	abs, err := filepath.Abs(cleaned)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(abs)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", fmt.Errorf("路径不是目录: %s", abs)
	}
	return abs, nil
}

func defaultSessionTitle(cfg ChannelConfig, msg *IncomingMessage) string {
	label := strings.TrimSpace(msg.ChatTitle)
	if label == "" {
		label = strings.TrimSpace(msg.UserName)
	}
	if label == "" {
		label = shortID(msg.ScopeKey)
	}
	return fmt.Sprintf("[%s] %s", cfg.Platform, label)
}

func nextBinding(channelID string, msg *IncomingMessage, existing *Binding, sessionID, dir string) Binding {
	out := Binding{
		ChannelID:    channelID,
		ScopeKey:     msg.ScopeKey,
		ChatID:       msg.ChatID,
		UserID:       msg.UserID,
		ChatTitle:    msg.ChatTitle,
		SessionID:    sessionID,
		Directory:    dir,
		LastActiveAt: time.Now().UnixMilli(),
	}
	if existing != nil {
		out.ID = existing.ID
		out.PermissionPolicyOverride = existing.PermissionPolicyOverride
		if out.ChatTitle == "" {
			out.ChatTitle = existing.ChatTitle
		}
	}
	return out
}

func effectivePermissionPolicy(cfg ChannelConfig, binding *Binding) string {
	if binding != nil && (binding.PermissionPolicyOverride == PermPolicyAsk || binding.PermissionPolicyOverride == PermPolicyAuto) {
		return binding.PermissionPolicyOverride
	}
	if cfg.PermissionPolicy == PermPolicyAuto {
		return PermPolicyAuto
	}
	return PermPolicyAsk
}
