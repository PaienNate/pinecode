package skills

// Skills a user switched off are named in one file rather than moved or
// rewritten where they were installed. Installed skills live in directories
// other tools own - `npx skills` writes ~/.agents/skills, a checkout may carry
// its own - so the switch has to live somewhere of ours, and a plain list of
// names is what survives a reinstall of the skill it names.

import (
	"os"
	"path/filepath"
	"strings"
)

// ReadDisabled returns the names listed in path. A missing file is an empty set,
// not an error: nobody has switched anything off yet.
func ReadDisabled(path string) map[string]struct{} {
	data, err := os.ReadFile(path)
	if err != nil {
		return map[string]struct{}{}
	}

	out := map[string]struct{}{}
	for _, line := range strings.Split(string(data), "\n") {
		name := strings.TrimSpace(line)
		if name == "" || strings.HasPrefix(name, "#") {
			continue
		}
		out[name] = struct{}{}
	}

	return out
}

// WriteDisabled replaces the list at path.
func WriteDisabled(path string, names map[string]struct{}) error {
	list := make([]string, 0, len(names))
	for name := range names {
		list = append(list, name)
	}
	sortStrings(list)

	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}

	body := strings.Join(list, "\n")
	if body != "" {
		body += "\n"
	}

	tmp, err := os.CreateTemp(filepath.Dir(path), ".disabled-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())

	if _, err := tmp.WriteString(body); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), 0o644); err != nil {
		return err
	}

	return os.Rename(tmp.Name(), path)
}

// DisableSkill adds name to the list at path. Idempotent.
func DisableSkill(path, name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return os.ErrInvalid
	}

	disabled := ReadDisabled(path)
	disabled[name] = struct{}{}

	return WriteDisabled(path, disabled)
}

// EnableSkill takes name off the list at path. Idempotent.
func EnableSkill(path, name string) error {
	disabled := ReadDisabled(path)
	delete(disabled, strings.TrimSpace(name))
	if len(disabled) == 0 {
		if err := os.Remove(path); err == nil || os.IsNotExist(err) {
			return nil
		}
	}

	return WriteDisabled(path, disabled)
}

// Filter drops the skills the user switched off.
func Filter(list []Skill, disabled map[string]struct{}) []Skill {
	if len(disabled) == 0 {
		return list
	}

	out := make([]Skill, 0, len(list))
	for _, skill := range list {
		if _, off := disabled[skill.Name]; off {
			continue
		}
		out = append(out, skill)
	}

	return out
}

func sortStrings(list []string) {
	for i := 1; i < len(list); i++ {
		for j := i; j > 0 && list[j] < list[j-1]; j-- {
			list[j], list[j-1] = list[j-1], list[j]
		}
	}
}
