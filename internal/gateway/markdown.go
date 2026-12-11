package gateway

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

// DefaultMaxChunkRunes bounds a single IM reply chunk when splitting long responses.
const DefaultMaxChunkRunes = 1800

// SplitMessage splits Markdown text into chunks of at most maxRunes runes while
// preferring newline boundaries and keeping fenced code blocks balanced across chunks.
func SplitMessage(text string, maxRunes int) []string {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil
	}
	if maxRunes <= 0 {
		maxRunes = DefaultMaxChunkRunes
	}
	if utf8.RuneCountInString(text) <= maxRunes {
		return []string{text}
	}

	lines := strings.Split(text, "\n")
	var chunks []string
	var cur strings.Builder
	curRunes := 0
	openFence := ""

	flush := func() {
		body := strings.TrimRight(cur.String(), "\n")
		if body == "" {
			cur.Reset()
			curRunes = 0
			return
		}
		if openFence != "" {
			body += "\n```"
		}
		chunks = append(chunks, body)
		cur.Reset()
		curRunes = 0
		if openFence != "" {
			cur.WriteString(openFence)
			cur.WriteByte('\n')
			curRunes = utf8.RuneCountInString(openFence) + 1
		}
	}

	for _, line := range lines {
		lineRunes := utf8.RuneCountInString(line)
		// Leave headroom for closing a fence if needed.
		limit := maxRunes
		if openFence != "" && limit > 16 {
			limit -= 6
		}

		// Handle a single line longer than limit by rune-slicing it safely.
		if lineRunes > limit {
			if curRunes > 0 {
				flush()
			}
			runes := []rune(line)
			for len(runes) > 0 {
				take := min(len(runes), limit)
				part := string(runes[:take])
				runes = runes[take:]
				if openFence != "" {
					chunks = append(chunks, openFence+"\n"+part+"\n```")
				} else {
					chunks = append(chunks, part)
				}
			}
			continue
		}

		addCost := lineRunes
		if curRunes > 0 {
			addCost++ // newline
		}
		if curRunes > 0 && curRunes+addCost > limit {
			flush()
		}
		if curRunes > 0 {
			cur.WriteByte('\n')
			curRunes++
		}
		cur.WriteString(line)
		curRunes += lineRunes

		if trimmed := strings.TrimSpace(line); strings.HasPrefix(trimmed, "```") {
			if openFence == "" {
				openFence = trimmed
			} else {
				openFence = ""
			}
		}
	}

	if cur.Len() > 0 {
		body := strings.TrimRight(cur.String(), "\n")
		if openFence != "" && body == openFence {
			// Skip dangling reopened fence at the very end.
			return chunks
		}
		if openFence != "" {
			body += "\n```"
		}
		chunks = append(chunks, body)
	}
	return chunks
}

// BuildPermissionCard builds a platform-neutral approval card for one pending permission request.
func BuildPermissionCard(req PermissionPrompt) Card {
	var body strings.Builder
	body.WriteString("**操作**：`")
	body.WriteString(req.Action)
	body.WriteString("`\n")
	if len(req.Resources) > 0 {
		body.WriteString("**资源**：\n")
		for _, r := range req.Resources {
			body.WriteString("- `")
			body.WriteString(r)
			body.WriteString("`\n")
		}
	}
	if msg := strings.TrimSpace(req.Message); msg != "" {
		body.WriteString("\n")
		body.WriteString(msg)
		body.WriteString("\n")
	}
	body.WriteString("\n也可直接回复：`1`（允许一次）、`2`（始终允许）或 `3`（拒绝）")

	prefix := "perm:" + req.SessionID + ":" + req.ID + ":"
	return Card{
		Title:  "需要权限确认",
		Header: "orange",
		Body:   strings.TrimSpace(body.String()),
		Footer: "会话 " + shortID(req.SessionID) + " · 与 Web UI 实时同步",
		Buttons: []CardButton{
			{Label: "允许一次", ActionID: "permission", Value: prefix + "once", Style: "primary"},
			{Label: "始终允许", ActionID: "permission", Value: prefix + "always", Style: "default"},
			{Label: "拒绝", ActionID: "permission", Value: prefix + "reject", Style: "danger"},
		},
	}
}

// BuildSettledPermissionCard renders a permission card after a decision was made.
func BuildSettledPermissionCard(req PermissionPrompt, decision, source string) Card {
	label := permissionDecisionLabel(decision)
	header := "green"
	if decision == "reject" {
		header = "red"
	}
	var body strings.Builder
	body.WriteString("**操作**：`")
	body.WriteString(req.Action)
	body.WriteString("`\n")
	if len(req.Resources) > 0 {
		body.WriteString("**资源**：`")
		body.WriteString(strings.Join(req.Resources, "`, `"))
		body.WriteString("`\n")
	}
	body.WriteString("\n**结果**：")
	body.WriteString(label)
	if source != "" {
		body.WriteString("（")
		body.WriteString(source)
		body.WriteString("）")
	}
	return Card{
		Title:    "权限已处理",
		Header:   header,
		Body:     body.String(),
		Footer:   "会话 " + shortID(req.SessionID),
		Disabled: true,
	}
}

// FormatPermissionText renders a plain/Markdown permission request for platforms without interactive cards.
func FormatPermissionText(req PermissionPrompt) string {
	var b strings.Builder
	b.WriteString("【需要权限确认】\n")
	b.WriteString("操作：")
	b.WriteString(req.Action)
	b.WriteByte('\n')
	if len(req.Resources) > 0 {
		b.WriteString("资源：\n")
		for _, r := range req.Resources {
			b.WriteString("- ")
			b.WriteString(r)
			b.WriteByte('\n')
		}
	}
	if msg := strings.TrimSpace(req.Message); msg != "" {
		b.WriteString("说明：")
		b.WriteString(msg)
		b.WriteByte('\n')
	}
	b.WriteString("\n请回复：1（允许一次）/ 2（始终允许）/ 3（拒绝），或发送 /approve /always /deny")
	return b.String()
}

func permissionDecisionLabel(decision string) string {
	switch decision {
	case "once":
		return "已允许一次"
	case "always":
		return "已始终允许"
	case "reject":
		return "已拒绝"
	default:
		return fmt.Sprintf("已处理 (%s)", decision)
	}
}

func shortID(id string) string {
	if len(id) <= 12 {
		return id
	}
	return id[:12]
}
