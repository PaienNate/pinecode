package contractimpl

import (
	"bytes"
	"context"
	"encoding/json"
	"log"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/danielgtaylor/huma/v2"
	"github.com/pmezard/go-difflib/difflib"

	"auth/api/contract"
	"auth/model"
	"auth/service/project"
	"auth/service/session"
)

func (d Deps) captureTurn(ctx context.Context, dir string) []byte {
	loc, err := project.ResolveDirectory(dir)
	if err != nil || loc.Vcs != "git" {
		return nil
	}
	root, err := d.fileRoot(dir)
	if err != nil {
		return nil
	}
	defer root.Close()
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	instanceData, err := filepath.Abs("data")
	if err != nil {
		return nil
	}
	if canonical, err := filepath.EvalSymlinks(instanceData); err == nil {
		instanceData = canonical
	}
	files, err := project.Capture(ctx, root, dir, func(path string) bool {
		full := filepath.Join(dir, path)
		if pathWithin(instanceData, full) {
			return true
		}
		canonical, err := filepath.EvalSymlinks(full)
		return err == nil && (canonical != full || pathWithin(instanceData, canonical))
	})
	if err != nil {
		log.Printf("turn snapshot unavailable: %v", err)
		return nil
	}
	raw, err := json.Marshal(files)
	if err != nil {
		log.Printf("encode turn snapshot: %v", err)
		return nil
	}
	return raw
}

func (d Deps) sessionDiff(req *contract.SessionDiffRequest) (any, error) {
	db, err := d.rdb()
	if err != nil {
		return nil, err
	}
	id := string(req.SessionID)
	if _, err := d.sessionAt(db, id); err != nil {
		return nil, err
	}
	lines := 3
	if req.Context != "" {
		lines, err = strconv.Atoi(req.Context)
		if err != nil || lines < 0 || lines > 10000 {
			return nil, humaBadRequest("invalid diff context")
		}
	}
	entries, err := session.ListEntries(db, id, "asc", 0)
	if err != nil {
		return nil, err
	}
	out := &contract.SessionDiffResponse{}
	out.Body.Data = []contract.FileDiffInfo{}
	type boundary struct{ end string }
	var turns []*boundary
	byPrompt := map[contract.SessionMessageID]int{}
	var current *boundary
	for _, row := range entries {
		switch row.Type {
		case "idle":
			if current != nil {
				current.end = row.ID
				current = nil
			}
		case "message":
			var msg struct {
				Role string `json:"role"`
			}
			if json.Unmarshal([]byte(row.Data), &msg) != nil || msg.Role != "user" {
				continue
			}
			if current == nil {
				current = &boundary{}
				turns = append(turns, current)
			}
			byPrompt[messageID(row.ID)] = len(turns) - 1
		}
	}
	if len(turns) == 0 && req.From == "" && req.To == "" {
		return out, nil
	}
	first := len(turns) - 1
	if req.From != "" {
		n, ok := byPrompt[req.From]
		if !ok {
			return nil, messageNotFound(id, string(req.From))
		}
		first = n
	}
	last := first
	if req.To != "" {
		n, ok := byPrompt[req.To]
		if !ok {
			return nil, messageNotFound(id, string(req.To))
		}
		last = n
	}
	if first < 0 || last < first {
		return nil, humaBadRequest("invalid turn range")
	}
	if turns[last].end == "" {
		// In-progress turn has no completed snapshot yet; return an empty list
		// instead of 409 so live UI diff panels stay quiet.
		return out, nil
	}
	ids := make([]string, 0, last-first+1)
	for _, turn := range turns[first : last+1] {
		ids = append(ids, turn.end)
	}
	var captures []model.TurnSnapshot
	if err := db.Select("idle_id", "directory").Where("session_id = ? AND idle_id IN ?", id, ids).Find(&captures).Error; err != nil {
		return nil, err
	}
	if len(captures) != len(ids) {
		// Non-git directories or pre-snapshot turns have no captured snapshots;
		// return an empty diff list rather than 409.
		return out, nil
	}
	byID := map[string]model.TurnSnapshot{}
	for _, capture := range captures {
		byID[capture.IdleID] = capture
	}
	start, end := byID[ids[0]], byID[ids[len(ids)-1]]
	for _, capture := range captures {
		if capture.Directory != start.Directory {
			return nil, huma.Error409Conflict("turn range spans a workspace move")
		}
	}
	if err := db.Select("before").Where("session_id = ? AND idle_id = ?", id, start.IdleID).Take(&start).Error; err != nil {
		return nil, err
	}
	if err := db.Select("after").Where("session_id = ? AND idle_id = ?", id, end.IdleID).Take(&end).Error; err != nil {
		return nil, err
	}
	var before, after map[string][]byte
	if err := json.Unmarshal(start.Before, &before); err != nil {
		return nil, err
	}
	if err := json.Unmarshal(end.After, &after); err != nil {
		return nil, err
	}
	out.Body.Data, err = diffCaptures(before, after, lines)
	if err != nil {
		return nil, err
	}
	return out, nil
}

func diffCaptures(before, after map[string][]byte, contextLines int) ([]contract.FileDiffInfo, error) {
	keys := make(map[string]struct{}, len(before)+len(after))
	for key := range before {
		keys[key] = struct{}{}
	}
	for key := range after {
		keys[key] = struct{}{}
	}
	names := make([]string, 0, len(keys))
	for key := range keys {
		names = append(names, key)
	}
	sort.Strings(names)
	result := []contract.FileDiffInfo{}
	for _, key := range names {
		a, had := before[key]
		b, has := after[key]
		if had == has && bytes.Equal(a, b) {
			continue
		}
		diff := contract.FileDiffInfo{File: key, Status: "modified"}
		left, right := "a/"+key, "b/"+key
		if !had {
			diff.Status = "added"
			left = "/dev/null"
		}
		if !has {
			diff.Status = "deleted"
			right = "/dev/null"
		}
		if strings.ContainsAny(key, "\n\r\t") || bytes.IndexByte(a, 0) >= 0 || bytes.IndexByte(b, 0) >= 0 || !utf8.Valid(a) || !utf8.Valid(b) || bytes.Count(a, []byte{'\n'})+bytes.Count(b, []byte{'\n'}) > 4000 {
			more := true
			diff.More = &more
			result = append(result, diff)
			continue
		}
		aLines, bLines := textLines(a), textLines(b)
		for _, op := range difflib.NewMatcher(aLines, bLines).GetOpCodes() {
			switch op.Tag {
			case 'r', 'd':
				diff.Deletions += int64(op.I2 - op.I1)
			}
			switch op.Tag {
			case 'r', 'i':
				diff.Additions += int64(op.J2 - op.J1)
			}
		}
		patch, err := difflib.GetUnifiedDiffString(difflib.UnifiedDiff{A: aLines, B: bLines, FromFile: left, ToFile: right, Context: contextLines})
		if err != nil {
			return nil, err
		}
		diff.Patch = patch
		result = append(result, diff)
	}
	return result, nil
}

func textLines(text []byte) []string {
	if len(text) == 0 {
		return nil
	}
	lines := strings.SplitAfter(string(text), "\n")
	if lines[len(lines)-1] == "" {
		return lines[:len(lines)-1]
	}
	lines[len(lines)-1] += "\n\\ No newline at end of file\n"
	return lines
}

// changedFilesFromCaptures returns the sorted relative paths whose contents
// changed between two serialized turn snapshots.
func changedFilesFromCaptures(beforeRaw, afterRaw []byte) []string {
	if len(beforeRaw) == 0 || len(afterRaw) == 0 {
		return nil
	}
	var before, after map[string][]byte
	if json.Unmarshal(beforeRaw, &before) != nil || json.Unmarshal(afterRaw, &after) != nil {
		return nil
	}
	keys := make(map[string]struct{}, len(before)+len(after))
	for k := range before {
		keys[k] = struct{}{}
	}
	for k := range after {
		keys[k] = struct{}{}
	}
	out := make([]string, 0, len(keys))
	for k := range keys {
		a, had := before[k]
		b, has := after[k]
		if had != has || !bytes.Equal(a, b) {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}
