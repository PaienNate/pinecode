package kvstore

// Match reports whether name matches the glob pattern. The syntax follows
// Redis/SQLite GLOB: `*` matches any sequence, `?` any single rune, and
// `[...]` a rune class (`[^...]` or `[!...]` negates it, `a-z` is a range).
func Match(pattern, name string) bool {
	return matchRunes([]rune(pattern), []rune(name))
}

func matchRunes(pattern, name []rune) bool {
	for len(pattern) > 0 {
		p := pattern[0]
		switch p {
		case '*':
			for len(pattern) > 1 && pattern[1] == '*' {
				pattern = pattern[1:]
			}
			if len(pattern) == 1 {
				return true
			}
			for i := 0; i <= len(name); i++ {
				if matchRunes(pattern[1:], name[i:]) {
					return true
				}
			}
			return false
		case '?':
			if len(name) == 0 {
				return false
			}
			pattern = pattern[1:]
			name = name[1:]
		case '[':
			if len(name) == 0 {
				return false
			}
			next, ok := matchClass(pattern, name[0])
			if !ok {
				return false
			}
			pattern = next
			name = name[1:]
		default:
			if len(name) == 0 || name[0] != p {
				return false
			}
			pattern = pattern[1:]
			name = name[1:]
		}
	}
	return len(name) == 0
}

func matchClass(pattern []rune, ch rune) ([]rune, bool) {
	i := 1
	negate := false
	if i < len(pattern) && (pattern[i] == '^' || pattern[i] == '!') {
		negate = true
		i++
	}
	matched := false
	first := true
	for i < len(pattern) {
		if pattern[i] == ']' && !first {
			if negate {
				return pattern[i+1:], !matched
			}
			return pattern[i+1:], matched
		}
		first = false
		lo := pattern[i]
		if i+2 < len(pattern) && pattern[i+1] == '-' && pattern[i+2] != ']' {
			hi := pattern[i+2]
			if ch >= lo && ch <= hi {
				matched = true
			}
			i += 3
			continue
		}
		if ch == lo {
			matched = true
		}
		i++
	}
	return pattern, false
}

// EscapeGlob brackets glob metacharacters so a literal prefix can be embedded in a pattern.
func EscapeGlob(literal string) string {
	out := make([]rune, 0, len(literal))
	for _, ch := range literal {
		switch ch {
		case '*', '?', '[':
			out = append(out, '[', ch, ']')
		case ']':
			out = append(out, '[', ']', ']')
		default:
			out = append(out, ch)
		}
	}
	return string(out)
}
