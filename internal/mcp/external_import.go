package mcp

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/pelletier/go-toml/v2"
)

const importedMarkerFile = ".mcp-imported.json"

type importedMarker struct {
	Imported []string `json:"imported"`
}

// ImportExternal discovers MCP server declarations from common local agent
// configs (~/.coddy/mcp.json, ~/.claude.json, ~/.cursor/mcp.json,
// ~/.config/opencode/opencode.json, ~/.codex/config.toml) and imports any new
// servers into <home>/mcp.json with disabled=true so nothing auto-starts until
// the user explicitly enables it.
//
// Existing entries in <home>/mcp.json always win. Previously imported names are
// recorded in <home>/.mcp-imported.json so removing a server in PineCode does
// not resurrect it on the next startup.
func ImportExternal(home, userHome string) (int, error) {
	home = strings.TrimSpace(home)
	if home == "" {
		return 0, nil
	}
	if strings.TrimSpace(userHome) == "" {
		resolved, err := os.UserHomeDir()
		if err != nil {
			return 0, fmt.Errorf("resolve user home: %w", err)
		}
		if strings.TrimSpace(resolved) == "" {
			return 0, nil
		}
		userHome = resolved
	}
	home = filepath.Clean(home)
	userHome = filepath.Clean(userHome)

	target, err := readRawFile(globalPath(home))
	if err != nil {
		return 0, err
	}

	seen := readImportedMarker(filepath.Join(home, importedMarkerFile))
	for name := range target.rows {
		seen[name] = true
	}

	candidates := collectExternalServers(home, userHome)
	if len(candidates) == 0 {
		return 0, nil
	}

	names := make([]string, 0, len(candidates))
	for name := range candidates {
		names = append(names, name)
	}
	sort.Strings(names)

	added := 0
	for _, name := range names {
		if seen[name] {
			continue
		}
		decl := candidates[name]
		if err := validateName(name); err != nil {
			continue
		}
		if err := validateDeclaration(decl); err != nil {
			continue
		}
		decl.Name = name
		decl.Disabled = true

		encoded, err := encodeDisabledEntry(decl)
		if err != nil {
			continue
		}
		target.rows[name] = encoded
		seen[name] = true
		added++
	}

	if added == 0 {
		return 0, nil
	}

	if err := target.write(); err != nil {
		return 0, fmt.Errorf("write imported MCP servers: %w", err)
	}
	if err := writeImportedMarker(filepath.Join(home, importedMarkerFile), seen); err != nil {
		return added, fmt.Errorf("write imported MCP marker: %w", err)
	}
	return added, nil
}

func encodeDisabledEntry(declaration Declaration) (json.RawMessage, error) {
	base, err := mergeEntry(nil, false, declaration)
	if err != nil {
		return nil, err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(base, &fields); err != nil {
		return nil, err
	}
	fields["disabled"] = json.RawMessage("true")
	return json.Marshal(fields)
}

func readImportedMarker(path string) map[string]bool {
	seen := map[string]bool{}
	raw, err := os.ReadFile(path)
	if err != nil {
		return seen
	}
	var marker importedMarker
	if err := json.Unmarshal(raw, &marker); err != nil {
		return seen
	}
	for _, name := range marker.Imported {
		if trimmed := strings.TrimSpace(name); trimmed != "" {
			seen[trimmed] = true
		}
	}
	return seen
}

func writeImportedMarker(path string, seen map[string]bool) error {
	names := make([]string, 0, len(seen))
	for name := range seen {
		names = append(names, name)
	}
	sort.Strings(names)
	body, err := json.MarshalIndent(importedMarker{Imported: names}, "", "  ")
	if err != nil {
		return err
	}
	body = append(body, '\n')
	return writeFileAtomic(path, body, 0o600)
}

func collectExternalServers(home, userHome string) map[string]Declaration {
	out := map[string]Declaration{}
	add := func(list []Declaration) {
		for _, decl := range list {
			if _, exists := out[decl.Name]; !exists {
				out[decl.Name] = decl
			}
		}
	}

	coddyHome := filepath.Clean(filepath.Join(userHome, ".coddy"))
	if home != coddyHome {
		add(readExternalJSONFile(filepath.Join(coddyHome, "mcp.json"), false))
	}
	add(readExternalJSONFile(filepath.Join(userHome, ".claude.json"), true))
	add(readExternalJSONFile(filepath.Join(userHome, ".cursor", "mcp.json"), false))
	add(readExternalOpenCodeFile(filepath.Join(userHome, ".config", "opencode", "opencode.json")))
	add(readExternalCodexFile(filepath.Join(userHome, ".codex", "config.toml")))
	return out
}

func readExternalJSONFile(path string, requireWrapper bool) []Declaration {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var rows map[string]json.RawMessage
	if requireWrapper {
		var doc map[string]json.RawMessage
		if err := json.Unmarshal(raw, &doc); err != nil {
			return nil
		}
		wrapped, ok := doc["mcpServers"]
		if !ok {
			return nil
		}
		if err := json.Unmarshal(wrapped, &rows); err != nil {
			return nil
		}
	} else {
		rows, err = decodeServerMap(raw)
		if err != nil {
			return nil
		}
	}
	return parseExternalRawMap(rows)
}

func readExternalOpenCodeFile(path string) []Declaration {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil
	}
	mcpRaw, ok := doc["mcp"]
	if !ok {
		return nil
	}
	var mcpObj map[string]json.RawMessage
	if err := json.Unmarshal(mcpRaw, &mcpObj); err != nil {
		return nil
	}
	if serversRaw, hasServers := mcpObj["servers"]; hasServers {
		var nested map[string]json.RawMessage
		if err := json.Unmarshal(serversRaw, &nested); err == nil {
			return parseExternalRawMap(nested)
		}
	}
	return parseExternalRawMap(mcpObj)
}

type codexConfigDocument struct {
	MCPServers map[string]codexMCPServer `toml:"mcp_servers"`
}

type codexMCPServer struct {
	Command     string            `toml:"command"`
	Args        []string          `toml:"args"`
	Env         map[string]string `toml:"env"`
	URL         string            `toml:"url"`
	Headers     map[string]string `toml:"headers"`
	HTTPHeaders map[string]string `toml:"http_headers"`
}

func readExternalCodexFile(path string) []Declaration {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var doc codexConfigDocument
	if err := toml.Unmarshal(raw, &doc); err != nil || len(doc.MCPServers) == 0 {
		return nil
	}

	names := make([]string, 0, len(doc.MCPServers))
	for name := range doc.MCPServers {
		names = append(names, name)
	}
	sort.Strings(names)

	out := make([]Declaration, 0, len(names))
	for _, name := range names {
		srv := doc.MCPServers[name]
		kind, err := normalizeTransport("", srv.Command, srv.URL)
		if err != nil {
			continue
		}
		headers := mergeMap(srv.Headers, srv.HTTPHeaders, false)
		out = append(out, Declaration{
			Name:     strings.TrimSpace(name),
			Type:     kind,
			Command:  srv.Command,
			Args:     append([]string(nil), srv.Args...),
			Env:      mergeMap(srv.Env, nil, false),
			URL:      srv.URL,
			Headers:  headers,
			Disabled: true,
		})
	}
	return out
}

func parseExternalRawMap(rows map[string]json.RawMessage) []Declaration {
	names := make([]string, 0, len(rows))
	for name := range rows {
		names = append(names, name)
	}
	sort.Strings(names)

	out := make([]Declaration, 0, len(names))
	for _, name := range names {
		decl, err := buildRawDeclaration(name, rows[name])
		if err != nil {
			continue
		}
		decl.Disabled = true
		out = append(out, decl)
	}
	return out
}
