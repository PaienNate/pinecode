// These types are the wire contract the web UI expects, and this package is the
// authority the TypeScript client is generated from: the UI is built out of what
// this package serves. Field names, optionality and shapes must match the
// frontend exactly, because it deserialises them without a schema check: a
// renamed field fails silently in the browser.

package contract

import (
	"github.com/danielgtaylor/huma/v2"
)

// Feature is one domain of the frontend contract.
// Enabled decides whether its routes are mounted. Disabled answers 404, which
// nothing in the UI handles, so every domain is mounted by default and an
// unimplemented one answers with the zero value of its response type.
// Turn a domain off only to prove it is gone.
type Feature struct {
	Name     string
	Enabled  bool
	Register func(huma.API, Handler)
}

// Features lists every domain the UI can call, ordered by how much the
// frontend depends on it: the head of the list is what makes the app boot,
// the tail is optional surface that can wait.
var Features = []Feature{
	{Name: "server", Enabled: true, Register: RegisterServer},     // 2 ops
	{Name: "location", Enabled: true, Register: RegisterLocation}, // 2 ops
	{Name: "kv", Enabled: true, Register: RegisterKV},             // 3 ops
	{Name: "project", Enabled: true, Register: RegisterProject},   // 2 ops
	{Name: "config", Enabled: true, Register: RegisterConfig},     // 3 ops
	{Name: "model", Enabled: true, Register: RegisterModel},       // 1 ops
	{Name: "provider", Enabled: true, Register: RegisterProvider}, // 5 ops
	{Name: "agent", Enabled: true, Register: RegisterAgent},       // 1 ops
	{Name: "team", Enabled: true, Register: RegisterTeam},         // 4 ops
	{Name: "session", Enabled: true, Register: RegisterSession},   // 31 ops
	{Name: "canvas", Enabled: true, Register: RegisterCanvas},
	{Name: "form", Enabled: true, Register: RegisterForm},                   // 1 ops
	{Name: "permission", Enabled: true, Register: RegisterPermission},       // 4 ops
	{Name: "filesystem", Enabled: true, Register: RegisterFilesystem},       // 7 ops
	{Name: "personalFiles", Enabled: true, Register: RegisterPersonalFiles}, // 4 ops
	{Name: "skill", Enabled: true, Register: RegisterSkill},                 // 4 ops
	{Name: "plugin", Enabled: true, Register: RegisterPlugin},               // 6 ops
	{Name: "command", Enabled: true, Register: RegisterCommand},             // 1 ops
	{Name: "vcs", Enabled: true, Register: RegisterVcs},                     // 5 ops
	{Name: "worktree", Enabled: true, Register: RegisterWorktree},           // 4 ops
	{Name: "shell", Enabled: true, Register: RegisterShell},                 // 4 ops
	{Name: "terminal", Enabled: true, Register: RegisterTerminal},           // 4 ops
	{Name: "mcp", Enabled: true, Register: RegisterMcp},                     // 7 ops
	{Name: "lsp", Enabled: true, Register: RegisterLsp},                     // 3 ops
	{Name: "event", Enabled: true, Register: RegisterEvent},                 // 1 ops
	{Name: "websearch", Enabled: true, Register: RegisterWebsearch},         // 1 ops
	{Name: "usage", Enabled: true, Register: RegisterUsage},                 // 1 ops
	{Name: "flag", Enabled: true, Register: RegisterFlag},                   // 1 ops
	{Name: "experimental", Enabled: true, Register: RegisterExperimental},   // 4 ops
	{Name: "prewalk", Enabled: true, Register: RegisterPrewalk},             // 2 ops
	{Name: "migration", Enabled: true, Register: RegisterMigration},         // 2 ops
	{Name: "search", Enabled: true, Register: RegisterSearch},               // 5 ops
	{Name: "memory", Enabled: true, Register: RegisterMemory},               // 16 ops
	{Name: "gateway", Enabled: true, Register: RegisterGateway},             // 9 ops
	{Name: "ssh", Enabled: true, Register: RegisterSSH},                     // 20 ops
	{Name: "toolbox", Enabled: true, Register: RegisterToolbox},             // 7 ops
}

// RegisterAll mounts every enabled domain.
func RegisterAll(api huma.API, h Handler) {
	for _, f := range Features {
		if !f.Enabled {
			continue
		}
		f.Register(api, h)
	}
}
