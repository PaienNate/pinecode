// Package clientpreset holds the client-fingerprint presets a provider row may
// wear: a name, a human label and the request headers of a well-known AI client.
//
// Why it exists: PineCode is a self-developed client. Some relays and upstream
// gateways only trust requests that look like the client they expect (an SDK
// banner, an IDE identity, a Referer), and answer ours with a 403, a 426 or a
// worse quota bucket. A preset copies the headers of a real client so the
// upstream sees a familiar one.
//
// Scope, and nothing else: a preset only writes request headers. It does not
// change the body, the wire protocol, the auth scheme, retries or any other
// behaviour - the row keeps talking to the plain original endpoint.
//
// The catalogue is ported from 9routerx (https://github.com/yanstd888/9routerx),
// whose impersonation identities were measured on the wire; every entry names
// the file it came from.
package clientpreset

import (
	_ "embed"
	"encoding/json"
	"sort"
	"strings"
	"sync"

	"auth/internal/host/version"
)

//go:embed clients.json
var clientsJSON []byte

// versionPlaceholder is replaced by the running version inside header values,
// so a preset can carry "PineCode/{{version}}" without pinning a literal.
const versionPlaceholder = "{{version}}"

// Header is one request header of a preset, in the order the client sends it.
type Header struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// Client is one preset client fingerprint.
type Client struct {
	// ID is the stable value stored in providers[].client_preset.
	ID string `json:"id"`
	// Label is the product name shown in the picker (never translated).
	Label string `json:"label"`
	// Family groups presets of the same product (claude-cli, opencode, ...).
	Family string `json:"family"`
	// Note is one line about what the fingerprint is and why it exists.
	Note string `json:"note"`
	// Source is the 9routerx file the headers were taken from.
	Source string `json:"source"`
	// Headers are applied to every request of the row, in this order.
	Headers []Header `json:"headers"`
}

// catalogue is the parsed clients.json.
type catalogue struct {
	Version     int      `json:"version"`
	Source      string   `json:"source"`
	Note        string   `json:"note"`
	Placeholder string   `json:"placeholder"`
	Clients     []Client `json:"clients"`
}

var (
	loadOnce sync.Once
	loaded   catalogue
	errLoad  error
	byID     map[string]Client
)

func load() {
	loadOnce.Do(func() {
		if err := json.Unmarshal(clientsJSON, &loaded); err != nil {
			errLoad = err
			return
		}
		byID = make(map[string]Client, len(loaded.Clients))
		for i, client := range loaded.Clients {
			id := strings.TrimSpace(client.ID)
			if id == "" {
				continue
			}
			resolved := client
			resolved.ID = id
			resolved.Headers = resolveHeaders(client.Headers)
			loaded.Clients[i] = resolved
			byID[id] = resolved
		}
	})
}

// resolveHeaders substitutes the version placeholder and drops empty entries.
func resolveHeaders(headers []Header) []Header {
	out := make([]Header, 0, len(headers))
	for _, header := range headers {
		name := strings.TrimSpace(header.Name)
		if name == "" {
			continue
		}
		value := header.Value
		if strings.Contains(value, versionPlaceholder) {
			value = strings.ReplaceAll(value, versionPlaceholder, version.Token())
		}
		out = append(out, Header{Name: name, Value: value})
	}
	return out
}

// Error reports why the catalogue could not be read (nil when it loaded).
func Error() error {
	load()
	return errLoad
}

// All returns every preset in catalogue order.
func All() []Client {
	load()
	out := make([]Client, len(loaded.Clients))
	copy(out, loaded.Clients)
	return out
}

// IDs returns every preset id, sorted, for validation and error messages.
func IDs() []string {
	load()
	out := make([]string, 0, len(byID))
	for id := range byID {
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}

// Lookup returns the preset with this id.
func Lookup(id string) (Client, bool) {
	load()
	client, ok := byID[strings.TrimSpace(id)]
	return client, ok
}

// Has reports whether id names a preset.
func Has(id string) bool {
	_, ok := Lookup(id)
	return ok
}

// Headers returns the preset's headers as a map for request application, in
// catalogue order (map iteration order is not preserved by callers that only
// need the set). An unknown id yields nil.
func Headers(id string) map[string]string {
	client, ok := Lookup(id)
	if !ok || len(client.Headers) == 0 {
		return nil
	}
	out := make(map[string]string, len(client.Headers))
	for _, header := range client.Headers {
		out[header.Name] = header.Value
	}
	return out
}

// Merge returns the preset's headers with extra written on top, so a row's own
// headers still win over the fingerprint. Either side may be nil.
func Merge(id string, extra map[string]string) map[string]string {
	base := Headers(id)
	if len(extra) == 0 {
		return base
	}
	if base == nil {
		base = make(map[string]string, len(extra))
	}
	for name, value := range extra {
		base[name] = value
	}
	return base
}

// Catalogue returns the metadata of the catalogue itself (source, note), for
// the settings screen that shows where the presets come from.
type Catalogue struct {
	Version     int      `json:"version"`
	Source      string   `json:"source"`
	Note        string   `json:"note"`
	Placeholder string   `json:"placeholder"`
	Clients     []Client `json:"clients"`
}

// Describe returns the catalogue with resolved headers, for the settings API.
func Describe() Catalogue {
	load()
	return Catalogue{
		Version:     loaded.Version,
		Source:      loaded.Source,
		Note:        loaded.Note,
		Placeholder: loaded.Placeholder,
		Clients:     All(),
	}
}
