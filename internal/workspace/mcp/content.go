package mcp

import (
	"encoding/base64"
	"fmt"
	"hash/fnv"
	"os"
	"path/filepath"
	"strings"

	piagent "github.com/PaienNate/pineagent"

	"auth/internal/workspace/tools/fs"
)

// This file decides what the model actually receives from a tool result.
//
// The rule is the one the read tool already follows: hand over what the model can
// take, and say in words what it cannot. A picture becomes an image block because
// the loop's content list carries images; anything else becomes a line naming
// what it was and where it went. Silently dropping a part would leave the model
// believing the server answered with nothing.

// joinText joins the text of every text part.
func joinText(parts []part) string {
	texts := make([]string, 0, len(parts))
	for _, part := range parts {
		if part.kind == partText {
			texts = append(texts, part.text)
		}
	}
	return joinLines(texts)
}

// joinLines joins non-empty lines.
func joinLines(lines []string) string {
	kept := make([]string, 0, len(lines))
	for _, line := range lines {
		if strings.TrimSpace(line) != "" {
			kept = append(kept, line)
		}
	}
	return strings.TrimSpace(strings.Join(kept, "\n"))
}

// image turns an image part into an image block, or into the line that says why
// it is not one.
//
// The size and format are normalized through the same path the read tool uses, so
// an image the provider would refuse never reaches the transcript: one rejected
// image fails every later request of the session, not just this one.
func (t *Tool) image(part part) (piagent.Content, string, bool) {
	label := fmt.Sprintf("image %s, %d bytes", orUnknown(part.mime), len(part.data))

	// The session knows whether its model can take a picture at all.
	if t.env != nil && t.env.ImageRefusal != nil {
		if err := t.env.ImageRefusal(); err != nil {
			return nil, fmt.Sprintf("[%s: not shown, %v]", label, err), false
		}
	}

	data, mimeType, err := fs.PrepareImageForModel(part.data)
	if err != nil {
		return nil, fmt.Sprintf("[%s: %v]", label, err), false
	}

	return piagent.ImageContent{
		Data:     base64.StdEncoding.EncodeToString(data),
		MIMEType: mimeType,
	}, "", true
}

// describeBinary words a part the model cannot be handed directly.
//
// A session directory exists for a turn with persistence on; anything written
// there can be read back with the read tool by the path this names. With no
// directory the part is still described, because knowing that the server sent
// 4 MB of something is more useful than silence.
func (t *Tool) describeBinary(toolName string, part part) string {
	label := fmt.Sprintf("%s resource, %d bytes", orUnknown(part.mime), len(part.data))

	if t.env == nil || t.env.SessionDir == "" {
		return fmt.Sprintf("[%s: not saved, this session has no directory]", label)
	}

	dir := filepath.Join(t.env.SessionDir, "mcp")
	if err := os.MkdirAll(dir, 0o755); err != nil { //nolint:gosec // dir is the session's own save directory
		return fmt.Sprintf("[%s: not saved, %v]", label, err)
	}

	name := fmt.Sprintf("%s-%08x%s", sanitizeFilePart(toolName), digestOf(part.data), extensionFor(part.mime))
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, part.data, 0o644); err != nil { //nolint:gosec // name is sanitized and built from the session's own dir
		return fmt.Sprintf("[%s: not saved, %v]", label, err)
	}

	return fmt.Sprintf("[%s: saved to %s]", label, path)
}

// orUnknown names a missing media type rather than leaving a blank.
func orUnknown(mime string) string {
	if strings.TrimSpace(mime) == "" {
		return "unknown type"
	}
	return mime
}

// sanitizeFilePart keeps a file name from carrying separators.
func sanitizeFilePart(value string) string {
	var out strings.Builder
	out.Grow(len(value))
	for _, char := range value {
		switch {
		case char >= 'a' && char <= 'z',
			char >= 'A' && char <= 'Z',
			char >= '0' && char <= '9',
			char == '_', char == '-':
			out.WriteRune(char)
		default:
			out.WriteByte('_')
		}
	}
	if out.Len() == 0 {
		return "resource"
	}
	return out.String()
}

// digestOf names a payload in a way that is stable across runs.
func digestOf(data []byte) uint32 {
	digest := fnv.New32a()
	_, _ = digest.Write(data)
	return digest.Sum32()
}

// extensionFor maps the media types worth naming to a file extension.
func extensionFor(mime string) string {
	switch strings.ToLower(strings.TrimSpace(strings.Split(mime, ";")[0])) {
	case "application/pdf":
		return ".pdf"
	case "application/json":
		return ".json"
	case "application/zip":
		return ".zip"
	case "audio/mpeg":
		return ".mp3"
	case "audio/wav":
		return ".wav"
	case "image/png":
		return ".png"
	case "image/jpeg":
		return ".jpg"
	case "image/gif":
		return ".gif"
	case "image/webp":
		return ".webp"
	case "text/csv":
		return ".csv"
	case "text/html":
		return ".html"
	case "text/plain":
		return ".txt"
	default:
		return ".bin"
	}
}
