package hashline

import (
	gotreesitter "github.com/odvcencio/gotreesitter"
	"github.com/odvcencio/gotreesitter/grammars/bash"
	"github.com/odvcencio/gotreesitter/grammars/c"
	golang "github.com/odvcencio/gotreesitter/grammars/go"
	"github.com/odvcencio/gotreesitter/grammars/java"
	"github.com/odvcencio/gotreesitter/grammars/javascript"
	"github.com/odvcencio/gotreesitter/grammars/json"
	"github.com/odvcencio/gotreesitter/grammars/markdown"
	python "github.com/odvcencio/gotreesitter/grammars/python"
	"github.com/odvcencio/gotreesitter/grammars/rust"
	"github.com/odvcencio/gotreesitter/grammars/tsx"
	"github.com/odvcencio/gotreesitter/grammars/typescript"
	"github.com/odvcencio/gotreesitter/grammars/yaml"
)

// The grammar table.
//
// Each grammar is its own package, so only the imported languages cost binary
// size. Twelve cover what this repository and its neighbours are written in;
// an extension outside the table simply keeps line anchors.
var grammarTable = map[string]func() *gotreesitter.Language{
	"go":   func() *gotreesitter.Language { return golang.Language() },
	"ts":   func() *gotreesitter.Language { return typescript.Language() },
	"tsx":  func() *gotreesitter.Language { return tsx.Language() },
	"js":   func() *gotreesitter.Language { return javascript.Language() },
	"py":   func() *gotreesitter.Language { return python.Language() },
	"rs":   func() *gotreesitter.Language { return rust.Language() },
	"json": func() *gotreesitter.Language { return json.Language() },
	"yaml": func() *gotreesitter.Language { return yaml.Language() },
	"md":   func() *gotreesitter.Language { return markdown.Language() },
	"bash": func() *gotreesitter.Language { return bash.Language() },
	"c":    func() *gotreesitter.Language { return c.Language() },
	"java": func() *gotreesitter.Language { return java.Language() },
}

// The accessors block.go names. They are thin on purpose: the table above is
// what decides which extensions a grammar covers, and these keep the switch in
// one place rather than two.
func goGrammar() *gotreesitter.Language   { return golang.Language() }
func tsGrammar() *gotreesitter.Language   { return typescript.Language() }
func tsxGrammar() *gotreesitter.Language  { return tsx.Language() }
func jsGrammar() *gotreesitter.Language   { return javascript.Language() }
func pyGrammar() *gotreesitter.Language   { return python.Language() }
func rsGrammar() *gotreesitter.Language   { return rust.Language() }
func jsonGrammar() *gotreesitter.Language { return json.Language() }
func yamlGrammar() *gotreesitter.Language { return yaml.Language() }
func mdGrammar() *gotreesitter.Language   { return markdown.Language() }
func bashGrammar() *gotreesitter.Language { return bash.Language() }
func cGrammar() *gotreesitter.Language    { return c.Language() }
func javaGrammar() *gotreesitter.Language { return java.Language() }
