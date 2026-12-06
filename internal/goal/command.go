// Package goal owns session goal commands and durable supervision state.
package goal

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

type Command struct {
	Action, Objective, Model string
	TokenBudget              int64
	HasTokenBudget           bool
	Replace                  bool
}

func word(s string) (string, string) {
	i := strings.IndexFunc(s, unicode.IsSpace)
	if i < 0 {
		return s, ""
	}
	return s[:i], strings.TrimSpace(s[i:])
}

func ParseCommand(text string) (Command, error) {
	text = strings.TrimSpace(text)
	switch text {
	case "", "status":
		return Command{Action: "status"}, nil
	case "pause", "resume":
		return Command{Action: text}, nil
	case "clear", "off", "reset", "none", "stop", "cancel":
		return Command{Action: "clear"}, nil
	}
	c := Command{Action: "set"}
	for strings.HasPrefix(text, "--") {
		var opt, v string
		opt, text = word(text)
		switch opt {
		case "--replace":
			c.Replace = true
		case "--model", "--tokens":
			v, text = word(text)
			if v == "" || strings.HasPrefix(v, "--") {
				return Command{}, fmt.Errorf("%s requires a value", opt)
			}
			if opt == "--model" {
				c.Model = v
				continue
			}
			n := strings.ToLower(v)
			mul := int64(1)
			if strings.HasSuffix(n, "k") {
				mul = 1000
				n = n[:len(n)-1]
			} else if strings.HasSuffix(n, "m") {
				mul = 1000000
				n = n[:len(n)-1]
			}
			x, err := strconv.ParseUint(n, 10, 63)
			if err != nil || x > uint64(math.MaxInt64/mul) {
				return Command{}, fmt.Errorf("invalid token budget %q", v)
			}
			c.TokenBudget = int64(x) * mul
			c.HasTokenBudget = true
		case "--":
			goto objective
		default:
			return Command{}, fmt.Errorf("unknown goal option %q", opt)
		}
	}
objective:
	if text == "" || utf8.RuneCountInString(text) > 4000 {
		return Command{}, errors.New("goal objective must contain 1–4000 characters")
	}
	c.Objective = text
	return c, nil
}
