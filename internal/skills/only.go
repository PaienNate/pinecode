package skills

import "strings"

// Only keeps the skills a group named, in the order the catalog reported them.
//
// It is a clearance, not a preference: a skill the group did not name is not
// offered, even when the workspace has it. An empty list therefore means "this
// group has no skills" — the opposite of the built-in tool face, where nil means
// every tool. The two spellings live one line apart in the team config, so the
// asymmetry is deliberate and documented in one place: here.
func Only(list []Skill, names []string) []Skill {
	if len(list) == 0 || len(names) == 0 {
		return nil
	}

	wanted := make(map[string]struct{}, len(names))
	for _, name := range names {
		if trimmed := strings.ToLower(strings.TrimSpace(name)); trimmed != "" {
			wanted[trimmed] = struct{}{}
		}
	}
	if len(wanted) == 0 {
		return nil
	}

	out := make([]Skill, 0, len(wanted))
	for _, skill := range list {
		key := strings.ToLower(strings.TrimSpace(skill.Name))
		if _, ok := wanted[key]; ok {
			out = append(out, skill)
			delete(wanted, key)
		}
	}
	return out
}
