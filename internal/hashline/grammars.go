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

// The grammar accessors block.go names. Each grammar is its own package, so
// only the imported languages cost binary size; extensions outside these twelve
// keep line anchors.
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
