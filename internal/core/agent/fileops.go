package agent

import (
	"encoding/json"
	"strings"

	piagent "github.com/PaienNate/pineagent"

	"auth/internal/workspace/hashline"
)

// FileOperations is the set of files a folded range named, kept so a summary
// can tell the next request which files the conversation already touched.
//
// It is extracted from the tool calls themselves rather than asked of the
// summarizer: a model that is told to list files invents them, and a path it
// invented reads exactly like one it read. Extracting is deterministic, costs no
// tokens, and cannot be wrong about what was called.
//
// The boundary is the tool surface, and it is a real one: only the tools that
// name a file in their arguments are recorded. A shell command that edits a file
// is not, because nothing in the call says which file it touched. Search and
// listing tools are not either: they name a directory to look in, not a file a
// later turn would need to reopen.
type FileOperations struct {
	// Read are files the conversation opened.
	Read []string `json:"read,omitempty"`
	// Modified are files the conversation wrote or edited.
	Modified []string `json:"modified,omitempty"`
}

// The tool names that put a file in each list. Anything absent from both is a
// tool whose arguments do not name a file the next turn could use.
var (
	readFileTools = map[string]struct{}{
		"read": {},
	}

	modifiedFileTools = map[string]struct{}{
		"write":       {},
		"edit":        {},
		"apply_patch": {},
		"mv":          {},
		"rm":          {},
		"touch":       {},
	}
)

// fileArgs is the part of a tool's arguments this extraction reads.
type fileArgs struct {
	Path  string `json:"path"`
	Src   string `json:"src"`
	Dst   string `json:"dst"`
	Input string `json:"input"`
}

// ExtractFileOperations collects the files a folded range touched, in the order
// they were first named.
//
// First-named order, not sorted: a reader of the summary sees the working set in
// the order the conversation built it, which is how a person recovers the thread
// of a piece of work.
func ExtractFileOperations(items []Item) FileOperations {
	var operations FileOperations
	readSeen := make(map[string]struct{})
	modifiedSeen := make(map[string]struct{})

	for _, item := range items {
		assistant, ok := item.Message.(piagent.AssistantMessage)
		if !ok {
			continue
		}

		for _, block := range assistant.Content {
			call, ok := block.(piagent.ToolCall)
			if !ok {
				continue
			}

			switch {
			case contains(readFileTools, call.Name):
				if path := callPath(call.Arguments); path != "" {
					if _, seen := readSeen[path]; !seen {
						readSeen[path] = struct{}{}
						operations.Read = append(operations.Read, path)
					}
				}

			case contains(modifiedFileTools, call.Name):
				for _, path := range callPaths(call.Name, call.Arguments) {
					if _, seen := modifiedSeen[path]; !seen {
						modifiedSeen[path] = struct{}{}
						operations.Modified = append(operations.Modified, path)
					}
				}
			}
		}
	}

	return operations
}

// callPath reads the path a tool call names, or "" when the arguments do not
// carry one this extraction can use.
func callPath(arguments json.RawMessage) string {
	if len(arguments) == 0 {
		return ""
	}

	var args fileArgs
	if json.Unmarshal(arguments, &args) != nil {
		return ""
	}

	return strings.TrimSpace(args.Path)
}

// callPaths reads all file paths a modifying tool call names, including
// hashline `edit` section headers and `MV` destinations.
func callPaths(name string, arguments json.RawMessage) []string {
	if len(arguments) == 0 {
		return nil
	}
	var args fileArgs
	if json.Unmarshal(arguments, &args) != nil {
		return nil
	}
	if name == "edit" && strings.TrimSpace(args.Input) != "" {
		patch, err := hashline.Parse(args.Input)
		if err != nil {
			return nil
		}
		out := make([]string, 0, len(patch.Sections))
		for _, section := range patch.Sections {
			if p := strings.TrimSpace(section.Path); p != "" {
				out = append(out, p)
			}
			for _, op := range section.Ops {
				if op.Kind == hashline.OpMove {
					if dest := strings.TrimSpace(op.Dest); dest != "" {
						out = append(out, dest)
					}
				}
			}
		}
		return out
	}
	var out []string
	for _, candidate := range []string{args.Path, args.Src, args.Dst} {
		if p := strings.TrimSpace(candidate); p != "" {
			out = append(out, p)
		}
	}
	return out
}
func contains(set map[string]struct{}, name string) bool {
	_, ok := set[name]
	return ok
}

// Merge folds an earlier fold's operations into these.
//
// A fold that follows another one only sees the messages since the previous
// boundary, so the files the earlier folds recorded would otherwise be
// forgotten on the second fold. The earlier list goes first: it is the older
// half of the working set.
func (o FileOperations) Merge(earlier FileOperations) FileOperations {
	merged := FileOperations{}
	merged.Read = unionPaths(earlier.Read, o.Read)
	merged.Modified = unionPaths(earlier.Modified, o.Modified)

	return merged
}

// unionPaths concatenates two path lists, dropping repeats and keeping the
// order in which each path first appeared.
func unionPaths(first, second []string) []string {
	if len(first) == 0 && len(second) == 0 {
		return nil
	}

	seen := make(map[string]struct{}, len(first)+len(second))
	out := make([]string, 0, len(first)+len(second))
	for _, list := range [][]string{first, second} {
		for _, path := range list {
			if path == "" {
				continue
			}
			if _, ok := seen[path]; ok {
				continue
			}
			seen[path] = struct{}{}
			out = append(out, path)
		}
	}

	return out
}

// Empty reports whether nothing was recorded, so a caller can leave the block
// out of a summary instead of writing two empty headings.
func (o FileOperations) Empty() bool {
	return len(o.Read) == 0 && len(o.Modified) == 0
}

// Render writes the operations as the block a summary carries.
//
// The tags are the same shape the rest of a summary uses: they wrap data, not
// instructions. A path is written verbatim so a later turn can reopen it without
// guessing at a rename.
func (o FileOperations) Render() string {
	if o.Empty() {
		return ""
	}

	var b strings.Builder
	b.WriteString("\n\n<files>\n")

	if len(o.Read) > 0 {
		b.WriteString("<read-files>\n")
		for _, path := range o.Read {
			b.WriteString(path + "\n")
		}
		b.WriteString("</read-files>\n")
	}

	if len(o.Modified) > 0 {
		b.WriteString("<modified-files>\n")
		for _, path := range o.Modified {
			b.WriteString(path + "\n")
		}
		b.WriteString("</modified-files>\n")
	}

	b.WriteString("</files>")

	return b.String()
}
