package hashline

import (
	"crypto/sha256"
	"encoding/hex"
	"path/filepath"
	"strings"
	"sync"

	gotreesitter "github.com/odvcencio/gotreesitter"
)

// BlockEnd resolves the syntax block whose opener is on a line.
//
// `PUT N*:` and `CUT N*` anchor on a whole construct rather than a line range,
// which is what makes an edit robust to a function growing: the model names the
// opening line it read, and the block's real extent is resolved here.
//
// The rule is the reference implementation's: walk up from the node that starts
// on that line while the parent still starts there, and take the outermost. A
// single-line node is not a block — the caller falls back to the line.
func BlockEnd(path, text string, line int) (int, bool) {
	lang := languageFor(path)
	if lang == nil || line < 1 {
		return 0, false
	}
	if len(text) > maxParsedBytes {
		// A very large file is parsed several times per edit; past this the
		// reference implementation treats it as having no grammar too.
		return 0, false
	}

	tree, err := parseCached(lang, path, text)
	if err != nil || tree == nil {
		return 0, false
	}
	root := tree.RootNode()
	if root == nil || root.HasError() {
		return 0, false
	}

	point := gotreesitter.Point{Row: uint32(line - 1), Column: 0}
	node := root.DescendantForPointRange(point, point)
	if node == nil {
		return 0, false
	}
	// The node at column 0 of a line is often a leaf; walk up to the outermost
	// ancestor that still opens on this line.
	for {
		parent := node.Parent()
		if parent == nil || parent.StartPoint().Row != uint32(line-1) {
			break
		}
		node = parent
	}
	if node.StartPoint().Row != uint32(line-1) {
		return 0, false
	}

	end := int(node.EndPoint().Row) + 1
	if end <= line {
		// A single-line construct: the caller asked for a block and got a line,
		// which the reference implementation warns about rather than guessing.
		return end, end > line
	}
	return end, true
}

type nodeSpan struct {
	kind      string
	startLine int
	endLine   int
}

// nodeChain returns the enclosing syntax constructs around a 1-based line,
// innermost first, using the cached tree-sitter parse. Returns nil for files
// without a grammar or with parse errors.
func nodeChain(path, text string, line int) []nodeSpan {
	lang := languageFor(path)
	if lang == nil || line < 1 || len(text) > maxParsedBytes {
		return nil
	}
	tree, err := parseCached(lang, path, text)
	if err != nil || tree == nil {
		return nil
	}
	root := tree.RootNode()
	if root == nil || root.HasError() {
		return nil
	}
	point := gotreesitter.Point{Row: uint32(line - 1), Column: 0}
	node := root.DescendantForPointRange(point, point)
	if node == nil {
		return nil
	}
	var chain []nodeSpan
	for cur := node; cur != nil; cur = cur.Parent() {
		start := int(cur.StartPoint().Row) + 1
		end := int(cur.EndPoint().Row) + 1
		if end <= start {
			continue
		}
		if cur.Parent() == nil {
			// Skip root source_file / program wrapper.
			continue
		}
		kind := cur.Type(lang)
		if len(chain) > 0 && chain[len(chain)-1].kind == kind && chain[len(chain)-1].startLine == start {
			continue
		}
		chain = append(chain, nodeSpan{kind: kind, startLine: start, endLine: end})
	}
	return chain
}

// parsesCleanly reports whether text parses without syntax errors under the
// file's grammar. Returns false when no grammar is registered (so recovery
// never rejects plain text files on parse checks).
func parsesCleanly(path, text string) bool {
	lang := languageFor(path)
	if lang == nil || len(text) > maxParsedBytes {
		return false
	}
	tree, err := parseCached(lang, path, text)
	if err != nil || tree == nil {
		return false
	}
	root := tree.RootNode()
	return root != nil && !root.HasError()
}

// maxParsedBytes is the largest source this package parses.
const maxParsedBytes = 4 * 1024 * 1024

// parseCache keeps recent trees. One edit parses its file several times
// (validity, boundary resolution, diff context), and a model edits the same file
// across turns, so the cache pays for itself immediately.
var (
	parseMu    sync.Mutex
	parseCache = map[string]*gotreesitter.Tree{}
	parseOrder []string
)

const parseCacheMax = 64

func parseCached(lang *gotreesitter.Language, path, text string) (*gotreesitter.Tree, error) {
	sum := sha256.Sum256([]byte(text))
	key := path + "\x00" + hex.EncodeToString(sum[:])

	parseMu.Lock()
	if tree, ok := parseCache[key]; ok {
		parseMu.Unlock()
		return tree, nil
	}
	parseMu.Unlock()

	parser := gotreesitter.NewParser(lang)
	tree, err := parser.Parse([]byte(text))
	if err != nil {
		return nil, err
	}

	parseMu.Lock()
	defer parseMu.Unlock()
	if _, exists := parseCache[key]; !exists {
		parseCache[key] = tree
		parseOrder = append(parseOrder, key)
		if len(parseOrder) > parseCacheMax {
			delete(parseCache, parseOrder[0])
			parseOrder = parseOrder[1:]
		}
	}
	return tree, nil
}

// languageFor picks a grammar by extension. An unmapped extension is not an
// error: block operations simply fall back to line anchors.
func languageFor(path string) *gotreesitter.Language {
	ext := strings.ToLower(filepath.Ext(path))
	switch ext {
	case ".go":
		return goGrammar()
	case ".ts", ".mts", ".cts":
		return tsGrammar()
	case ".tsx", ".jsx":
		return tsxGrammar()
	case ".js", ".mjs", ".cjs":
		return jsGrammar()
	case ".py", ".pyi":
		return pyGrammar()
	case ".rs":
		return rsGrammar()
	case ".json":
		return jsonGrammar()
	case ".yaml", ".yml":
		return yamlGrammar()
	case ".md", ".markdown":
		return mdGrammar()
	case ".sh", ".bash", ".zsh":
		return bashGrammar()
	case ".c", ".h":
		return cGrammar()
	case ".java":
		return javaGrammar()
	}
	return nil
}
