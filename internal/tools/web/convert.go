package web

import (
	"strings"
	"unicode"

	"golang.org/x/net/html"
)

// blockTags end a line of output and start a new one.
var blockTags = map[string]struct{}{
	"p": {}, "div": {}, "section": {}, "article": {}, "header": {},
	"main": {}, "figure": {}, "figcaption": {},
	"blockquote": {}, "table": {}, "thead": {}, "tbody": {}, "tr": {},
	"ul": {}, "ol": {}, "li": {}, "dl": {}, "dt": {}, "dd": {},
	"h1": {}, "h2": {}, "h3": {}, "h4": {}, "h5": {}, "h6": {}, "hr": {},
}

// skipTags never contribute text: either they are not prose, or their content
// would be markdown that the reader did not write. Nav, footer and aside are
// page chrome around the article, which is what a reader asked for.
var skipTags = map[string]struct{}{
	"script": {}, "style": {}, "noscript": {}, "template": {},
	"svg": {}, "canvas": {}, "iframe": {}, "form": {}, "button": {},
	"select": {}, "option": {}, "head": {},
	"nav": {}, "footer": {}, "aside": {},
}

// HTMLToMarkdown turns article HTML into the markdown the tool hands the model.
//
// It is deliberately a small subset: headings, paragraphs, links, lists,
// emphasis, code and images are what a documentation page is made of, and each
// of them reads far better as markdown than as a tag soup. Anything else keeps
// its text.
func HTMLToMarkdown(source string) (string, error) {
	source = strings.TrimSpace(source)
	if source == "" {
		return "", nil
	}

	root, err := html.Parse(strings.NewReader(source))
	if err != nil {
		return "", err
	}

	var out strings.Builder
	walk(root, &out)

	return collapse(out.String()), nil
}

// walk renders one node and its children.
func walk(node *html.Node, out *strings.Builder) {
	if node.Type == html.TextNode {
		// Source HTML wraps prose arbitrarily; a markdown line is wrapped by the
		// reader, so runs of whitespace collapse to one space. The space at the
		// edge of a text node is kept: it separates the words either side of an
		// inline element, as in "Hello <strong>world</strong>".
		out.WriteString(collapseSpaces(node.Data))
		return
	}

	if node.Type == html.ElementNode {
		if _, skip := skipTags[node.Data]; skip {
			return
		}
		switch node.Data {
		case "h1", "h2", "h3", "h4", "h5", "h6":
			level := int(node.Data[1] - '0')
			newline(out, 2)
			out.WriteString(strings.Repeat("#", level) + " ")
			walkChildren(node, out)
			newline(out, 2)
			return
		case "br":
			out.WriteString("\n")
			return
		case "hr":
			newline(out, 2)
			out.WriteString("---")
			newline(out, 2)
			return
		case "li":
			newline(out, 1)
			out.WriteString("- ")
			walkChildren(node, out)
			newline(out, 1)
			return
		case "pre":
			newline(out, 2)
			out.WriteString("```\n")
			out.WriteString(strings.Trim(textOf(node), "\n"))
			out.WriteString("\n```")
			newline(out, 2)
			return
		case "code":
			if text := textOf(node); text != "" {
				out.WriteString("`" + text + "`")
			}
			return
		case "strong", "b":
			wrap(out, "**", node)
			return
		case "em", "i":
			wrap(out, "*", node)
			return
		case "a":
			href := attr(node, "href")
			text := strings.TrimSpace(textOf(node))
			switch {
			case text == "":
				walkChildren(node, out)
			case href == "" || strings.HasPrefix(href, "#") || strings.HasPrefix(strings.ToLower(strings.TrimSpace(href)), "data:"):
				out.WriteString(text)
			default:
				out.WriteString("[" + text + "](" + href + ")")
			}
			return
		case "img":
			alt := strings.TrimSpace(attr(node, "alt"))
			src := strings.TrimSpace(attr(node, "src"))
			if src != "" {
				if strings.HasPrefix(strings.ToLower(src), "data:") {
					if alt != "" {
						out.WriteString("![" + alt + "](inline-data-omitted)")
					}
				} else {
					out.WriteString("![" + alt + "](" + src + ")")
				}
			}
			return
		case "blockquote":
			newline(out, 2)
			var inner strings.Builder
			walkChildren(node, &inner)
			for _, line := range strings.Split(strings.TrimSpace(inner.String()), "\n") {
				out.WriteString("> " + line + "\n")
			}
			newline(out, 2)
			return
		}

		if _, block := blockTags[node.Data]; block {
			newline(out, 2)
			walkChildren(node, out)
			newline(out, 2)
			return
		}
	}

	walkChildren(node, out)
}

// walkChildren renders every child of a node.
func walkChildren(node *html.Node, out *strings.Builder) {
	for child := node.FirstChild; child != nil; child = child.NextSibling {
		walk(child, out)
	}
}

// wrap renders a node's children between two markers when it has any text.
func wrap(out *strings.Builder, marker string, node *html.Node) {
	text := strings.TrimSpace(textOf(node))
	if text == "" {
		return
	}
	out.WriteString(marker)
	out.WriteString(text)
	out.WriteString(marker)
}

// textOf collects the visible text under a node without any markup.
func textOf(node *html.Node) string {
	if node.Type == html.TextNode {
		return node.Data
	}
	if node.Type == html.ElementNode {
		if _, skip := skipTags[node.Data]; skip {
			return ""
		}
		if node.Data == "br" {
			return "\n"
		}
	}

	var b strings.Builder
	for child := node.FirstChild; child != nil; child = child.NextSibling {
		b.WriteString(textOf(child))
	}

	return b.String()
}

// attr returns one attribute of an element, or the empty string.
func attr(node *html.Node, key string) string {
	for _, a := range node.Attr {
		if a.Key == key {
			return a.Val
		}
	}

	return ""
}

// newline ensures at least n newlines end the output, so two blocks never run
// together when the source had no whitespace between them.
func newline(out *strings.Builder, n int) {
	current := out.String()
	have := 0
	for i := len(current) - 1; i >= 0 && current[i] == '\n'; i-- {
		have++
	}
	if have == 0 && len(current) == 0 {
		return
	}
	for ; have < n; have++ {
		out.WriteString("\n")
	}
}

// collapseSpaces turns every run of whitespace into one space, keeping the
// space at each edge of the node.
func collapseSpaces(text string) string {
	var b strings.Builder
	b.Grow(len(text))
	space := false
	for _, r := range text {
		if unicode.IsSpace(r) {
			if !space {
				b.WriteByte(' ')
				space = true
			}
			continue
		}
		space = false
		b.WriteRune(r)
	}

	return b.String()
}

// collapse trims trailing spaces, drops empty runs of lines and bounds the
// number of blank lines between blocks to one.
func collapse(source string) string {
	lines := strings.Split(source, "\n")
	out := make([]string, 0, len(lines))
	blank := 0
	for _, line := range lines {
		line = strings.TrimRight(line, " \t")
		if strings.TrimSpace(line) == "" {
			blank++
			if blank > 1 {
				continue
			}
			out = append(out, "")
			continue
		}
		blank = 0
		out = append(out, line)
	}

	return strings.TrimSpace(strings.Join(out, "\n"))
}
