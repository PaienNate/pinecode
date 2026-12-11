// Package skills loads the markdown instruction files a turn may pull in.
//
// A skill is a file with YAML frontmatter and a body of instructions. The
// catalog of names and descriptions goes into the system prompt; the body is
// only read when the model asks for it, so ten skills cost ten lines of context
// instead of ten documents.
package skills

import (
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// Skill is one loaded instruction file.
type Skill struct {
	Name        string
	Description string
	Version     string
	// Routes says when the skill applies, in one line, when the body is long.
	Routes  string
	Content string
	// Path is where the skill was read from, for diagnostics.
	Path string
	// Scope is where the skill came from: ScopeBundled, ScopeGlobal or
	// ScopeProject. An empty scope means the caller did not say.
	Scope string
}

// The three places a skill can come from. The settings page groups by them: the
// ones compiled into the binary, the ones in the user's home, and the ones in
// the working directory.
const (
	ScopeBundled = "bundled"
	ScopeGlobal  = "global"
	ScopeProject = "project"
)

// Root is a directory skills are read from and the scope its skills belong to.
type Root struct {
	Dir   string
	Scope string
}

// frontmatter is the optional header of a skill file.
type frontmatter struct {
	Name        string `yaml:"name"`
	Description string `yaml:"description"`
	Routes      string `yaml:"routes"`
	Metadata    struct {
		Version string `yaml:"version"`
	} `yaml:"metadata"`
}

// Load reads every skill under roots, one level deep: taking dir/SKILL.md and
// loose .md/.mdc files.
//
// A later root wins over an earlier one by name, which is how a project skill
// replaces a bundled skill of the same name.
func Load(roots []string) []Skill {
	scoped := make([]Root, 0, len(roots))
	for _, root := range roots {
		scoped = append(scoped, Root{Dir: root})
	}

	return LoadScoped(scoped)
}

// LoadScoped is Load over roots that each name their scope, so a caller can say
// where a skill it lists came from. A later root still wins over an earlier one
// by name.
func LoadScoped(roots []Root) []Skill {
	byName := map[string]Skill{}
	order := []string{}

	for _, root := range roots {
		if strings.TrimSpace(root.Dir) == "" {
			continue
		}
		entries, err := os.ReadDir(root.Dir)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			full := filepath.Join(root.Dir, entry.Name())
			isDir := entry.IsDir()
			if !isDir && entry.Type()&os.ModeSymlink != 0 {
				// Follow symlinks so skills installed via `npx skills` (which
				// commonly links directories into ~/.agents/skills or agent
				// skill folders) are discovered like regular directories/files.
				info, err := os.Stat(full)
				if err != nil {
					continue
				}
				isDir = info.IsDir()
			}
			if isDir {
				nested := filepath.Join(full, "SKILL.md")
				data, err := os.ReadFile(nested)
				if err != nil {
					continue
				}
				if skill, ok := parse(nested, data); ok {
					skill.Scope = root.Scope
					store(byName, &order, skill)
				}
				continue
			}
			ext := strings.ToLower(filepath.Ext(entry.Name()))
			if ext != ".md" && ext != ".mdc" {
				continue
			}
			data, err := os.ReadFile(full)
			if err != nil {
				continue
			}
			if skill, ok := parse(full, data); ok {
				skill.Scope = root.Scope
				store(byName, &order, skill)
			}
		}
	}

	return ordered(byName, order)
}

// LoadFS reads skills from an embedded filesystem, one level deep, the same
// shape Load expects on disk.
func LoadFS(fsys fs.FS, root string) []Skill {
	byName := map[string]Skill{}
	order := []string{}

	entries, err := fs.ReadDir(fsys, root)
	if err != nil {
		return nil
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		path := root + "/" + entry.Name() + "/SKILL.md"
		data, err := fs.ReadFile(fsys, path)
		if err != nil {
			continue
		}
		if skill, ok := parse(path, data); ok {
			store(byName, &order, skill)
		}
	}

	return ordered(byName, order)
}

// Catalog renders the names and descriptions the prompt carries.
// Merge combines catalogs, where a later skill replaces an earlier one of the
// same name, so a project skill beats the bundled one it shadows.
func Merge(lists ...[]Skill) []Skill {
	byName := map[string]Skill{}
	for _, list := range lists {
		for _, skill := range list {
			byName[skill.Name] = skill
		}
	}

	out := make([]Skill, 0, len(byName))
	for _, skill := range byName {
		out = append(out, skill)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Name < out[j].Name })

	return out
}

func Catalog(list []Skill) string {
	if len(list) == 0 {
		return ""
	}

	var builder strings.Builder
	for _, skill := range list {
		builder.WriteString("- `")
		builder.WriteString(skill.Name)
		builder.WriteString("`: ")
		builder.WriteString(oneLine(skill.Description, skill.Routes))
		builder.WriteByte('\n')
	}

	return strings.TrimRight(builder.String(), "\n")
}

// Find looks a skill up by name, accepting the leading slash of an invocation.
func Find(list []Skill, name string) (Skill, bool) {
	clean := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(name), "/"))
	for _, skill := range list {
		if strings.ToLower(skill.Name) == clean {
			return skill, true
		}
	}

	return Skill{}, false
}

// Names lists the skill names, for an error that tells the model what it can ask
// for.
func Names(list []Skill) []string {
	out := make([]string, 0, len(list))
	for _, skill := range list {
		out = append(out, skill.Name)
	}

	return out
}

func store(byName map[string]Skill, order *[]string, skill Skill) {
	if _, seen := byName[skill.Name]; !seen {
		*order = append(*order, skill.Name)
	}
	byName[skill.Name] = skill
}

func ordered(byName map[string]Skill, order []string) []Skill {
	out := make([]Skill, 0, len(order))
	for _, name := range order {
		if skill, ok := byName[name]; ok {
			out = append(out, skill)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Name < out[j].Name })

	return out
}

// parse reads a skill file: frontmatter for the metadata, the rest for the body.
func parse(path string, data []byte) (Skill, bool) {
	base := filepath.Base(path)
	defaultName := strings.TrimSuffix(base, filepath.Ext(base))
	if strings.EqualFold(base, "SKILL.md") {
		dirName := filepath.Base(filepath.Dir(path))
		if dirName != "" && dirName != "." && dirName != "/" {
			defaultName = dirName
		}
	}
	skill := Skill{
		Name: defaultName,
		Path: path,
	}

	body, header := splitFrontmatter(string(data))
	skill.Content = strings.TrimSpace(body)

	if header != "" {
		var meta frontmatter
		if err := yaml.Unmarshal([]byte(header), &meta); err == nil {
			if strings.TrimSpace(meta.Name) != "" {
				skill.Name = strings.TrimSpace(meta.Name)
			}
			skill.Description = strings.TrimSpace(meta.Description)
			skill.Routes = strings.TrimSpace(meta.Routes)
			skill.Version = strings.TrimSpace(meta.Metadata.Version)
		}
	}

	// A skill with no description and no body is not a skill: it is a stray
	// markdown file, and listing it would only confuse the model.
	if skill.Description == "" && skill.Content == "" {
		return Skill{}, false
	}

	return skill, true
}

// splitFrontmatter separates a leading `---` block from the body.
func splitFrontmatter(text string) (body string, header string) {
	trimmed := strings.TrimPrefix(text, "\ufeff")
	if !strings.HasPrefix(trimmed, "---") {
		return trimmed, ""
	}

	rest := trimmed[3:]
	if !strings.HasPrefix(rest, "\n") && !strings.HasPrefix(rest, "\r\n") {
		return trimmed, ""
	}
	rest = strings.TrimPrefix(strings.TrimPrefix(rest, "\r\n"), "\n")

	end := strings.Index(rest, "\n---")
	if end < 0 {
		return trimmed, ""
	}

	header = strings.TrimSpace(rest[:end])
	body = rest[end+4:]
	body = strings.TrimPrefix(body, "\r\n")
	body = strings.TrimPrefix(body, "\n")

	return body, header
}

// oneLine keeps a catalog entry on one line.
func oneLine(values ...string) string {
	for _, value := range values {
		if collapsed := strings.Join(strings.Fields(value), " "); collapsed != "" {
			return collapsed
		}
	}

	return "(no description)"
}
