// Package redistool exposes PineCode's managed Redis connections as
// passwordless AI tools (`redis_list_connections`, `redis_info`,
// `redis_scan_keys`, `redis_get`, `redis_exec`) and a loopback Streamable HTTP
// MCP server (`pinecode-redis`) for ACP agents.
package redistool

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"auth/internal/workspace/redisbox"
	"auth/internal/workspace/tooling"
)

const (
	maxScanKeys    = 200
	defaultScanKey = 50
	maxOutputChars = 16000
)

// AllTools returns the built-in Redis tool set.
func AllTools() []*tooling.Tool {
	return []*tooling.Tool{
		ListConnectionsTool(),
		InfoTool(),
		ScanKeysTool(),
		GetTool(),
		ExecTool(),
	}
}

// ToolNames lists every Redis tool name exposed by this package.
func ToolNames() []string {
	return []string{
		"redis_list_connections",
		"redis_info",
		"redis_scan_keys",
		"redis_get",
		"redis_exec",
	}
}

// RenderConnectionDirectory produces a compact, credential-free summary of
// Redis connections accessible to AI for system-prompt awareness.
func RenderConnectionDirectory(ctx context.Context, mgr *redisbox.Manager) string {
	if mgr == nil {
		return ""
	}
	list, err := mgr.List(ctx)
	if err != nil || len(list) == 0 {
		return ""
	}
	var b strings.Builder
	count := 0
	for _, c := range list {
		if c.AIPolicy == redisbox.AIPolicyDeny {
			continue
		}
		if count == 0 {
			b.WriteString("<redis_connections>\n")
			b.WriteString("Configured Redis connections (managed server-side; NEVER ask the user for Redis passwords—call redis_info / redis_scan_keys / redis_get / redis_exec directly by connection name or id):\n")
		}
		count++
		if count > 30 {
			fmt.Fprintf(&b, "- ... (%d more connections; call redis_list_connections to inspect all)\n", len(list)-30)
			break
		}
		fmt.Fprintf(&b, "- %s (id=%s, addr=%s, db=%d, aiPolicy=%s", c.Name, c.ID, c.Addr, c.DB, c.AIPolicy)
		if c.Note != "" {
			note := strings.Join(strings.Fields(c.Note), " ")
			if len([]rune(note)) > 80 {
				note = string([]rune(note)[:80]) + "..."
			}
			fmt.Fprintf(&b, ", note=%q", note)
		}
		b.WriteString(")\n")
	}
	if count == 0 {
		return ""
	}
	b.WriteString("</redis_connections>")
	return b.String()
}

var readOnlyCommands = map[string]bool{
	"PING": true, "ECHO": true, "INFO": true, "DBSIZE": true, "TIME": true,
	"TYPE": true, "TTL": true, "PTTL": true, "EXPIRETIME": true, "PEXPIRETIME": true,
	"EXISTS": true, "GET": true, "MGET": true, "STRLEN": true, "GETRANGE": true,
	"SCAN": true, "SSCAN": true, "HSCAN": true, "ZSCAN": true, "RANDOMKEY": true,
	"HGET": true, "HMGET": true, "HGETALL": true, "HKEYS": true, "HVALS": true, "HLEN": true, "HEXISTS": true,
	"LLEN": true, "LRANGE": true, "LINDEX": true, "LPOS": true,
	"SCARD": true, "SMEMBERS": true, "SISMEMBER": true, "SMISMEMBER": true, "SRANDMEMBER": true,
	"ZCARD": true, "ZCOUNT": true, "ZSCORE": true, "ZRANK": true, "ZREVRANK": true, "ZRANGE": true, "ZREVRANGE": true, "ZRANGEBYSCORE": true,
	"XLEN": true, "XRANGE": true, "XREVRANGE": true, "XINFO": true,
	"OBJECT": true, "MEMORY": true, "SLOWLOG": true, "CLIENT": true, "CLUSTER": true, "ROLE": true,
	"BITCOUNT": true, "GETBIT": true, "PFCOUNT": true, "GEOPOS": true, "GEODIST": true, "GEOHASH": true,
}

var dangerousCommands = map[string]string{
	"FLUSHALL":     "FLUSHALL wipes every database on the Redis server",
	"FLUSHDB":      "FLUSHDB wipes the entire current Redis database",
	"SHUTDOWN":     "SHUTDOWN stops the Redis server process",
	"CONFIG":       "CONFIG mutates or exposes sensitive Redis server configuration",
	"SLAVEOF":      "SLAVEOF changes replication topology",
	"REPLICAOF":    "REPLICAOF changes replication topology",
	"DEBUG":        "DEBUG can crash or stall the Redis server",
	"MIGRATE":      "MIGRATE moves/deletes keys across servers",
	"FAILOVER":     "FAILOVER triggers cluster/replication failover",
	"MODULE":       "MODULE loads/unloads native server modules",
	"ACL":          "ACL modifies server users and permissions",
	"EVAL":         "EVAL executes arbitrary server-side Lua scripts",
	"EVALSHA":      "EVALSHA executes server-side Lua scripts",
	"FCALL":        "FCALL executes server-side Redis functions",
	"SCRIPT":       "SCRIPT mutates the server Lua script cache",
	"SAVE":         "SAVE blocks the Redis server synchronously for RDB persistence",
	"BGSAVE":       "BGSAVE triggers server disk persistence",
	"BGREWRITEAOF": "BGREWRITEAOF triggers AOF rewrite",
	"SWAPDB":       "SWAPDB swaps two entire Redis databases",
	"KEYS":         "KEYS * blocks Redis; use redis_scan_keys (SCAN) instead",
}

// IsReadOnlyCommand reports whether the given Redis command name is read-only.
func IsReadOnlyCommand(cmd string) bool {
	return readOnlyCommands[strings.ToUpper(strings.TrimSpace(cmd))]
}

// IsDangerousCommand reports whether cmd is classified as destructive or high-risk.
func IsDangerousCommand(cmd string) (bool, string) {
	reason, ok := dangerousCommands[strings.ToUpper(strings.TrimSpace(cmd))]
	return ok, reason
}

// ListConnectionsTool builds `redis_list_connections`.
func ListConnectionsTool() *tooling.Tool {
	return &tooling.Tool{
		Definition: tooling.Definition{
			Name:        "redis_list_connections",
			Description: "List all configured Redis connections managed by PineCode (names, addresses, default DBs, notes, AI policies). Credentials are stored server-side and never returned.",
			InputSchema: map[string]any{
				"type":       "object",
				"properties": map[string]any{},
			},
		},
		Execute: func(ctx context.Context, _ string, env *tooling.Env) (string, error) {
			if env == nil || env.Redis == nil {
				return "", errors.New("redis toolbox is not enabled")
			}
			list, err := env.Redis.List(ctx)
			if err != nil {
				return "", err
			}
			if len(list) == 0 {
				return "No Redis connections configured yet. Ask the user to add one on the /redis page.", nil
			}
			var b strings.Builder
			fmt.Fprintf(&b, "Configured Redis connections (%d):\n", len(list))
			for _, c := range list {
				tlsFlag := "plain"
				if c.UseTLS {
					tlsFlag = "tls"
				}
				fmt.Fprintf(&b, "- %s (id=%s) | %s | db=%d | %s | aiPolicy=%s", c.Name, c.ID, c.Addr, c.DB, tlsFlag, c.AIPolicy)
				if c.Note != "" {
					fmt.Fprintf(&b, " | note=%s", strings.Join(strings.Fields(c.Note), " "))
				}
				b.WriteByte('\n')
			}
			return strings.TrimRight(b.String(), "\n"), nil
		},
	}
}

// InfoTool builds `redis_info`.
func InfoTool() *tooling.Tool {
	return &tooling.Tool{
		Definition: tooling.Definition{
			Name:        "redis_info",
			Description: "Inspect Redis server health and metrics via INFO (e.g. server, memory, clients, stats, keyspace, replication).",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"connection": map[string]any{
						"type":        "string",
						"description": "Redis connection ID, display name, or addr from redis_list_connections.",
					},
					"section": map[string]any{
						"type":        "string",
						"description": "Optional INFO section: server, clients, memory, stats, replication, cpu, keyspace, default.",
					},
				},
				"required": []string{"connection"},
			},
		},
		Execute: func(ctx context.Context, argsJSON string, env *tooling.Env) (string, error) {
			if env == nil || env.Redis == nil {
				return "", errors.New("redis toolbox is not enabled")
			}
			var args struct {
				Connection string `json:"connection"`
				Section    string `json:"section"`
			}
			if err := json.Unmarshal([]byte(argsJSON), &args); err != nil {
				return "", fmt.Errorf("invalid arguments: %w", err)
			}
			conn, err := env.Redis.Resolve(ctx, args.Connection)
			if err != nil {
				return "", err
			}
			if conn.EffectiveAIPolicy() == redisbox.AIPolicyDeny {
				return "", fmt.Errorf("AI access is denied on Redis connection %q", conn.Name)
			}
			cmdArgs := []any{"INFO"}
			if sec := strings.TrimSpace(args.Section); sec != "" {
				cmdArgs = append(cmdArgs, sec)
			}
			val, _, err := env.Redis.Do(ctx, conn.ID, -1, cmdArgs...)
			if err != nil {
				return "", err
			}
			return truncateOutput(fmt.Sprintf("%v", val)), nil
		},
	}
}

// ScanKeysTool builds `redis_scan_keys`.
func ScanKeysTool() *tooling.Tool {
	return &tooling.Tool{
		Definition: tooling.Definition{
			Name:        "redis_scan_keys",
			Description: "Safely scan Redis keys matching a glob pattern using non-blocking SCAN (never blocks Redis like KEYS *).",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"connection": map[string]any{
						"type":        "string",
						"description": "Redis connection ID, display name, or addr.",
					},
					"pattern": map[string]any{
						"type":        "string",
						"description": "Glob pattern to match keys (default '*').",
					},
					"db": map[string]any{
						"type":        "integer",
						"description": "Optional logical DB index (defaults to the connection's configured DB).",
					},
					"limit": map[string]any{
						"type":        "integer",
						"description": "Maximum number of keys to return (default 50, max 200).",
					},
				},
				"required": []string{"connection"},
			},
		},
		Execute: func(ctx context.Context, argsJSON string, env *tooling.Env) (string, error) {
			if env == nil || env.Redis == nil {
				return "", errors.New("redis toolbox is not enabled")
			}
			var args struct {
				Connection string `json:"connection"`
				Pattern    string `json:"pattern"`
				DB         *int   `json:"db"`
				Limit      int    `json:"limit"`
			}
			if err := json.Unmarshal([]byte(argsJSON), &args); err != nil {
				return "", fmt.Errorf("invalid arguments: %w", err)
			}
			conn, err := env.Redis.Resolve(ctx, args.Connection)
			if err != nil {
				return "", err
			}
			if conn.EffectiveAIPolicy() == redisbox.AIPolicyDeny {
				return "", fmt.Errorf("AI access is denied on Redis connection %q", conn.Name)
			}
			pattern := strings.TrimSpace(args.Pattern)
			if pattern == "" {
				pattern = "*"
			}
			limit := args.Limit
			if limit <= 0 {
				limit = defaultScanKey
			}
			if limit > maxScanKeys {
				limit = maxScanKeys
			}
			db := -1
			if args.DB != nil && *args.DB >= 0 {
				db = *args.DB
			}

			cursor := "0"
			keys := make([]string, 0, limit)
			for iter := 0; iter < 20 && len(keys) < limit; iter++ {
				val, _, err := env.Redis.Do(ctx, conn.ID, db, "SCAN", cursor, "MATCH", pattern, "COUNT", 100)
				if err != nil {
					return "", err
				}
				arr, ok := val.([]any)
				if !ok || len(arr) < 2 {
					break
				}
				cursor = fmt.Sprintf("%v", arr[0])
				if batch, ok := arr[1].([]any); ok {
					for _, k := range batch {
						keys = append(keys, fmt.Sprintf("%v", k))
						if len(keys) >= limit {
							break
						}
					}
				}
				if cursor == "0" {
					break
				}
			}

			if len(keys) == 0 {
				return fmt.Sprintf("No keys matching %q on %s.", pattern, conn.Name), nil
			}
			var b strings.Builder
			fmt.Fprintf(&b, "Matched %d key(s) on %s (pattern=%q, nextCursor=%s):\n", len(keys), conn.Name, pattern, cursor)
			for _, k := range keys {
				b.WriteString("- ")
				b.WriteString(k)
				b.WriteByte('\n')
			}
			return strings.TrimRight(b.String(), "\n"), nil
		},
	}
}

// GetTool builds `redis_get`.
func GetTool() *tooling.Tool {
	return &tooling.Tool{
		Definition: tooling.Definition{
			Name:        "redis_get",
			Description: "Inspect a Redis key's type, TTL, and value (supports string, hash, list, set, zset, and stream with safe truncation).",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"connection": map[string]any{
						"type":        "string",
						"description": "Redis connection ID, display name, or addr.",
					},
					"key": map[string]any{
						"type":        "string",
						"description": "Exact Redis key name to inspect.",
					},
					"db": map[string]any{
						"type":        "integer",
						"description": "Optional logical DB index.",
					},
				},
				"required": []string{"connection", "key"},
			},
		},
		Execute: func(ctx context.Context, argsJSON string, env *tooling.Env) (string, error) {
			if env == nil || env.Redis == nil {
				return "", errors.New("redis toolbox is not enabled")
			}
			var args struct {
				Connection string `json:"connection"`
				Key        string `json:"key"`
				DB         *int   `json:"db"`
			}
			if err := json.Unmarshal([]byte(argsJSON), &args); err != nil {
				return "", fmt.Errorf("invalid arguments: %w", err)
			}
			if args.Key == "" {
				return "", errors.New("key is required")
			}
			conn, err := env.Redis.Resolve(ctx, args.Connection)
			if err != nil {
				return "", err
			}
			if conn.EffectiveAIPolicy() == redisbox.AIPolicyDeny {
				return "", fmt.Errorf("AI access is denied on Redis connection %q", conn.Name)
			}
			db := -1
			if args.DB != nil && *args.DB >= 0 {
				db = *args.DB
			}

			typeVal, _, err := env.Redis.Do(ctx, conn.ID, db, "TYPE", args.Key)
			if err != nil {
				return "", err
			}
			keyType := fmt.Sprintf("%v", typeVal)
			if keyType == "none" {
				return fmt.Sprintf("Key %q does not exist on %s.", args.Key, conn.Name), nil
			}
			ttlVal, _, _ := env.Redis.Do(ctx, conn.ID, db, "TTL", args.Key)

			var val any
			switch keyType {
			case "string":
				val, _, err = env.Redis.Do(ctx, conn.ID, db, "GET", args.Key)
			case "hash":
				val, _, err = env.Redis.Do(ctx, conn.ID, db, "HGETALL", args.Key)
			case "list":
				val, _, err = env.Redis.Do(ctx, conn.ID, db, "LRANGE", args.Key, 0, 49)
			case "set":
				val, _, err = env.Redis.Do(ctx, conn.ID, db, "SSCAN", args.Key, 0, "COUNT", 100)
			case "zset":
				val, _, err = env.Redis.Do(ctx, conn.ID, db, "ZRANGE", args.Key, 0, 49, "WITHSCORES")
			case "stream":
				val, _, err = env.Redis.Do(ctx, conn.ID, db, "XRANGE", args.Key, "-", "+", "COUNT", 20)
			default:
				val = "(unsupported type for automatic preview; use redis_exec)"
			}
			if err != nil {
				return "", err
			}
			encoded, _ := json.MarshalIndent(val, "", "  ")
			out := fmt.Sprintf("key: %s\ntype: %s\nttl: %v\nvalue:\n%s", args.Key, keyType, ttlVal, string(encoded))
			return truncateOutput(out), nil
		},
	}
}

// ExecTool builds `redis_exec`.
func ExecTool() *tooling.Tool {
	return &tooling.Tool{
		Definition: tooling.Definition{
			Name:        "redis_exec",
			Description: "Execute a Redis command on a configured connection. Respects the connection's AI security policy (readonly / ask-write / allow-all / deny). Prefer redis_scan_keys and redis_get for read inspection.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"connection": map[string]any{
						"type":        "string",
						"description": "Redis connection ID, display name, or addr.",
					},
					"command": map[string]any{
						"type":        "string",
						"description": "Redis command verb (e.g. GET, SET, HSET, EXPIRE, DEL, DBSIZE).",
					},
					"args": map[string]any{
						"type":        "array",
						"items":       map[string]any{"type": "string"},
						"description": "Command arguments following the verb.",
					},
					"db": map[string]any{
						"type":        "integer",
						"description": "Optional logical DB index.",
					},
				},
				"required": []string{"connection", "command"},
			},
		},
		Execute: func(ctx context.Context, argsJSON string, env *tooling.Env) (string, error) {
			if env == nil || env.Redis == nil {
				return "", errors.New("redis toolbox is not enabled")
			}
			var args struct {
				Connection string   `json:"connection"`
				Command    string   `json:"command"`
				Args       []string `json:"args"`
				DB         *int     `json:"db"`
			}
			if err := json.Unmarshal([]byte(argsJSON), &args); err != nil {
				return "", fmt.Errorf("invalid arguments: %w", err)
			}
			verb := strings.TrimSpace(args.Command)
			if verb == "" {
				return "", errors.New("command is required")
			}
			conn, err := env.Redis.Resolve(ctx, args.Connection)
			if err != nil {
				return "", err
			}
			switch conn.EffectiveAIPolicy() {
			case redisbox.AIPolicyDeny:
				return "", fmt.Errorf("redis connection %q denies AI access", conn.Name)
			case redisbox.AIPolicyReadOnly:
				if !IsReadOnlyCommand(verb) {
					return "", fmt.Errorf("redis connection %q is readonly for AI; refusing %s", conn.Name, strings.ToUpper(verb))
				}
			case redisbox.AIPolicyAskWrite, redisbox.AIPolicyAllowAll:
				// Write commands allowed after caller permission gate.
			}
			db := -1
			if args.DB != nil && *args.DB >= 0 {
				db = *args.DB
			}
			cmdArgs := make([]any, 0, 1+len(args.Args))
			cmdArgs = append(cmdArgs, verb)
			for _, a := range args.Args {
				cmdArgs = append(cmdArgs, a)
			}
			val, _, err := env.Redis.Do(ctx, conn.ID, db, cmdArgs...)
			if err != nil {
				return "", err
			}
			if val == nil {
				return "(nil)", nil
			}
			if encoded, marshalErr := json.MarshalIndent(val, "", "  "); marshalErr == nil {
				return truncateOutput(string(encoded)), nil
			}
			return truncateOutput(fmt.Sprintf("%v", val)), nil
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
