// Package mqtttool exposes PineCode's embedded MQTT console as passwordless AI
// tools (`mqtt_list_connections`, `mqtt_status`, `mqtt_search_messages`,
// `mqtt_subscribe`, `mqtt_publish`) and a loopback Streamable HTTP MCP server
// (`pinecode-mqtt`) for ACP agents.
package mqtttool

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"auth/internal/workspace/mqttbox"
	"auth/internal/workspace/tooling"
)

const maxOutputChars = 16000

// AllTools returns the built-in MQTT tool set.
func AllTools() []*tooling.Tool {
	return []*tooling.Tool{
		ListConnectionsTool(),
		StatusTool(),
		SearchMessagesTool(),
		SubscribeTool(),
		PublishTool(),
	}
}

// ToolNames lists every MQTT tool name exposed by this package.
func ToolNames() []string {
	return []string{
		"mqtt_list_connections",
		"mqtt_status",
		"mqtt_search_messages",
		"mqtt_subscribe",
		"mqtt_publish",
	}
}

// RenderConnectionDirectory produces a compact, credential-free summary of
// MQTT brokers configured in the embedded console for system-prompt awareness.
func RenderConnectionDirectory(ctx context.Context, mgr *mqttbox.Manager) string {
	if mgr == nil {
		return ""
	}
	list, err := mgr.ListConnections(ctx)
	if err != nil || len(list) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("<mqtt_connections>\n")
	b.WriteString("Configured MQTT brokers (managed server-side; NEVER ask the user for broker passwords—call mqtt_status / mqtt_search_messages / mqtt_subscribe / mqtt_publish directly by connection name or id):\n")
	for i, c := range list {
		if i >= 30 {
			fmt.Fprintf(&b, "- ... (%d more brokers; call mqtt_list_connections to inspect all)\n", len(list)-30)
			break
		}
		state := "disconnected"
		if c.Connected {
			state = "connected"
		}
		fmt.Fprintf(&b, "- %s (id=%s, broker=%s, status=%s)\n", c.Name, c.ID, c.BrokerURL, state)
	}
	b.WriteString("</mqtt_connections>")
	return b.String()
}

// ListConnectionsTool builds `mqtt_list_connections`.
func ListConnectionsTool() *tooling.Tool {
	return &tooling.Tool{
		Definition: tooling.Definition{
			Name:        "mqtt_list_connections",
			Description: "List all configured MQTT broker connections in PineCode (names, broker URLs, connection status, subscriptions). Passwords are stored server-side and never returned.",
			InputSchema: map[string]any{
				"type":       "object",
				"properties": map[string]any{},
			},
		},
		Execute: func(ctx context.Context, _ string, env *tooling.Env) (string, error) {
			if env == nil || env.MQTT == nil {
				return "", errors.New("mqtt toolbox is not enabled")
			}
			list, err := env.MQTT.ListConnections(ctx)
			if err != nil {
				return "", err
			}
			if len(list) == 0 {
				return "No MQTT connections configured yet. Ask the user to add one on the /mqtt page.", nil
			}
			var b strings.Builder
			fmt.Fprintf(&b, "Configured MQTT brokers (%d):\n", len(list))
			for _, c := range list {
				state := "disconnected"
				if c.Connected {
					state = "connected"
				}
				fmt.Fprintf(&b, "- %s (id=%s) | %s | status=%s | subs=%d\n", c.Name, c.ID, c.BrokerURL, state, c.SubscriptionCount)
			}
			return strings.TrimRight(b.String(), "\n"), nil
		},
	}
}

// StatusTool builds `mqtt_status`.
func StatusTool() *tooling.Tool {
	return &tooling.Tool{
		Definition: tooling.Definition{
			Name:        "mqtt_status",
			Description: "Inspect live connection state, active topic subscriptions, message counters, and topic statistics for an MQTT broker connection.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"connection": map[string]any{
						"type":        "string",
						"description": "MQTT connection ID, display name, or broker URL from mqtt_list_connections.",
					},
				},
				"required": []string{"connection"},
			},
		},
		Execute: func(ctx context.Context, argsJSON string, env *tooling.Env) (string, error) {
			if env == nil || env.MQTT == nil {
				return "", errors.New("mqtt toolbox is not enabled")
			}
			var args struct {
				Connection string `json:"connection"`
			}
			if err := json.Unmarshal([]byte(argsJSON), &args); err != nil {
				return "", fmt.Errorf("invalid arguments: %w", err)
			}
			status, conn, err := env.MQTT.Status(ctx, args.Connection)
			if err != nil {
				return "", err
			}
			raw, _ := json.MarshalIndent(map[string]any{
				"connection": conn.Name,
				"id":         conn.ID,
				"brokerUrl":  conn.BrokerURL,
				"status":     status,
			}, "", "  ")
			return truncateOutput(string(raw)), nil
		},
	}
}

// SearchMessagesTool builds `mqtt_search_messages`.
func SearchMessagesTool() *tooling.Tool {
	return &tooling.Tool{
		Definition: tooling.Definition{
			Name:        "mqtt_search_messages",
			Description: "Query recent or filtered MQTT messages stored in PineCode's local BRIN message store for a broker connection (filter by topic substring and/or payload substring).",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"connection": map[string]any{
						"type":        "string",
						"description": "MQTT connection ID, display name, or broker URL.",
					},
					"topic": map[string]any{
						"type":        "string",
						"description": "Optional topic filter substring.",
					},
					"payload": map[string]any{
						"type":        "string",
						"description": "Optional payload filter substring.",
					},
					"limit": map[string]any{
						"type":        "integer",
						"description": "Max messages to return (default 30, max 200).",
					},
				},
				"required": []string{"connection"},
			},
		},
		Execute: func(ctx context.Context, argsJSON string, env *tooling.Env) (string, error) {
			if env == nil || env.MQTT == nil {
				return "", errors.New("mqtt toolbox is not enabled")
			}
			var args struct {
				Connection string `json:"connection"`
				Topic      string `json:"topic"`
				Payload    string `json:"payload"`
				Limit      int    `json:"limit"`
			}
			if err := json.Unmarshal([]byte(argsJSON), &args); err != nil {
				return "", fmt.Errorf("invalid arguments: %w", err)
			}
			limit := args.Limit
			if limit <= 0 {
				limit = 30
			}
			items, conn, err := env.MQTT.SearchMessages(ctx, args.Connection, args.Topic, args.Payload, limit)
			if err != nil {
				return "", err
			}
			if len(items) == 0 {
				return fmt.Sprintf("No stored MQTT messages found on %s (topic=%q, payload=%q).", conn.Name, args.Topic, args.Payload), nil
			}
			var b strings.Builder
			fmt.Fprintf(&b, "Found %d message(s) on %s:\n", len(items), conn.Name)
			for _, m := range items {
				ts := time.Unix(0, m.Timestamp).Format("15:04:05.000")
				dir := "in"
				if m.Out {
					dir = "out"
				}
				payloadPreview := m.Text
				if payloadPreview == "" {
					payloadPreview = m.Payload
				}
				if len([]rune(payloadPreview)) > 400 {
					payloadPreview = string([]rune(payloadPreview)[:400]) + "..."
				}
				fmt.Fprintf(&b, "- [%s] seq=%d dir=%s qos=%d retain=%v topic=%s | %s\n",
					ts, m.Seq, dir, m.QoS, m.Retain, m.Topic, payloadPreview)
			}
			return truncateOutput(strings.TrimRight(b.String(), "\n")), nil
		},
	}
}

// SubscribeTool builds `mqtt_subscribe`.
func SubscribeTool() *tooling.Tool {
	return &tooling.Tool{
		Definition: tooling.Definition{
			Name:        "mqtt_subscribe",
			Description: "Subscribe a configured MQTT connection to a topic filter (auto-connecting to the broker if needed). Received messages appear in the MQTT UI and can be queried via mqtt_search_messages.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"connection": map[string]any{
						"type":        "string",
						"description": "MQTT connection ID, display name, or broker URL.",
					},
					"topic": map[string]any{
						"type":        "string",
						"description": "MQTT topic filter (supports + and # wildcards).",
					},
					"qos": map[string]any{
						"type":        "integer",
						"description": "QoS level 0, 1, or 2 (default 0).",
					},
				},
				"required": []string{"connection", "topic"},
			},
		},
		Execute: func(ctx context.Context, argsJSON string, env *tooling.Env) (string, error) {
			if env == nil || env.MQTT == nil {
				return "", errors.New("mqtt toolbox is not enabled")
			}
			var args struct {
				Connection string `json:"connection"`
				Topic      string `json:"topic"`
				QoS        byte   `json:"qos"`
			}
			if err := json.Unmarshal([]byte(argsJSON), &args); err != nil {
				return "", fmt.Errorf("invalid arguments: %w", err)
			}
			res, conn, err := env.MQTT.Subscribe(ctx, args.Connection, args.Topic, args.QoS)
			if err != nil {
				return "", err
			}
			raw, _ := json.MarshalIndent(map[string]any{
				"connection": conn.Name,
				"subscribed": args.Topic,
				"qos":        args.QoS,
				"result":     res,
			}, "", "  ")
			return string(raw), nil
		},
	}
}

// PublishTool builds `mqtt_publish`.
func PublishTool() *tooling.Tool {
	return &tooling.Tool{
		Definition: tooling.Definition{
			Name:        "mqtt_publish",
			Description: "Publish an MQTT message to a topic on a configured broker connection (auto-connecting if needed).",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"connection": map[string]any{
						"type":        "string",
						"description": "MQTT connection ID, display name, or broker URL.",
					},
					"topic": map[string]any{
						"type":        "string",
						"description": "Destination MQTT topic (no wildcards).",
					},
					"payload": map[string]any{
						"type":        "string",
						"description": "Message payload (UTF-8 string or base64 when encoding='base64').",
					},
					"encoding": map[string]any{
						"type":        "string",
						"enum":        []string{"utf8", "base64"},
						"description": "Payload encoding: utf8 (default) or base64.",
					},
					"qos": map[string]any{
						"type":        "integer",
						"description": "QoS level 0, 1, or 2 (default 0).",
					},
					"retain": map[string]any{
						"type":        "boolean",
						"description": "Whether the broker should retain this message (default false).",
					},
				},
				"required": []string{"connection", "topic", "payload"},
			},
		},
		Execute: func(ctx context.Context, argsJSON string, env *tooling.Env) (string, error) {
			if env == nil || env.MQTT == nil {
				return "", errors.New("mqtt toolbox is not enabled")
			}
			var args struct {
				Connection string `json:"connection"`
				Topic      string `json:"topic"`
				Payload    string `json:"payload"`
				Encoding   string `json:"encoding"`
				QoS        byte   `json:"qos"`
				Retain     bool   `json:"retain"`
			}
			if err := json.Unmarshal([]byte(argsJSON), &args); err != nil {
				return "", fmt.Errorf("invalid arguments: %w", err)
			}
			conn, err := env.MQTT.Publish(ctx, args.Connection, args.Topic, args.Payload, args.Encoding, args.QoS, args.Retain)
			if err != nil {
				return "", err
			}
			return fmt.Sprintf("Published message to %s on %s (qos=%d, retain=%v, bytes=%d).", args.Topic, conn.Name, args.QoS, args.Retain, len(args.Payload)), nil
		},
	}
}

func truncateOutput(s string) string {
	runes := []rune(s)
	if len(runes) <= maxOutputChars {
		return s
	}
	return string(runes[:maxOutputChars]) + fmt.Sprintf("\n... (truncated %d chars)", len(runes)-maxOutputChars)
}
