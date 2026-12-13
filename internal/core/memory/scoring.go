package memory

import (
	"encoding/binary"
	"math"
	"strings"
	"time"
	"unicode"
)

const (
	// ShadowThreshold is the strength below which non-pinned memories softly
	// sink into the shadow layer during Dream consolidation.
	ShadowThreshold = 0.15

	// BaseHalfLifeDays is the default Weibull-like decay half-life before
	// recall reinforcement stretches it.
	BaseHalfLifeDays = 14.0

	// WorkingMemoryTTLHours matches Mnemopi's 24h working-memory window;
	// items older than TTL/2 (12h) are eligible for sleep promotion.
	WorkingMemoryTTLHours = 24

	// Tier2DegradeDays and Tier3DegradeDays control episodic degradation.
	Tier2DegradeDays = 21
	Tier3DegradeDays = 60
)

// VeracityWeight mirrors Mnemopi's explicit provenance weight multipliers.
func VeracityWeight(v Veracity) float64 {
	switch v {
	case VeracityStated, VeracityConfirmed:
		return 1.0
	case VeracityUnknown:
		return 0.8
	case VeracityInferred:
		return 0.7
	case VeracityImported:
		return 0.6
	case VeracityTool:
		return 0.5
	case VeracityFalse:
		return 0.0
	default:
		return 0.8
	}
}

// DegradeTierWeight returns the recall multiplier for an episodic degradation tier.
func DegradeTierWeight(tier int) float64 {
	switch {
	case tier <= 1:
		return 1.0
	case tier == 2:
		return 0.85
	default:
		return 0.70
	}
}

// ComputeStrength calculates active memory strength in [0, 1] using a smooth
// recall-reinforced Weibull decay curve (k = 1.15). Pinned memories stay at 1.0.
func ComputeStrength(now time.Time, lastTouch time.Time, recallCount int, pinned bool) float64 {
	if pinned {
		return 1.0
	}
	if lastTouch.IsZero() {
		return 1.0
	}
	days := now.Sub(lastTouch).Hours() / 24.0
	if days <= 0 {
		return 1.0
	}
	if recallCount < 0 {
		recallCount = 0
	}
	// Each recall stretches the half-life logarithmically so frequently used
	// memories resist forgetting naturally.
	halfLife := BaseHalfLifeDays * (1.0 + 0.65*math.Log1p(float64(recallCount)))
	const shape = 1.15
	lambda := halfLife / math.Pow(math.Ln2, 1.0/shape)
	strength := math.Exp(-math.Pow(days/lambda, shape))
	return clamp01(strength)
}

// EstimateDecayDaysRemaining returns whole days until a non-pinned memory
// decays below ShadowThreshold, or -1 if pinned/already shadow.
func EstimateDecayDaysRemaining(now time.Time, lastTouch time.Time, recallCount int, pinned bool, tier Tier) int {
	if pinned || tier == TierShadow {
		return -1
	}
	if lastTouch.IsZero() {
		lastTouch = now
	}
	if recallCount < 0 {
		recallCount = 0
	}
	halfLife := BaseHalfLifeDays * (1.0 + 0.65*math.Log1p(float64(recallCount)))
	const shape = 1.15
	lambda := halfLife / math.Pow(math.Ln2, 1.0/shape)
	// Solve exp(-(t/lambda)^shape) = ShadowThreshold for t.
	targetDays := lambda * math.Pow(-math.Log(ShadowThreshold), 1.0/shape)
	elapsed := math.Max(0, now.Sub(lastTouch).Hours()/24.0)
	rem := targetDays - elapsed
	if rem <= 0 {
		return 0
	}
	return int(math.Ceil(rem))
}

func normalizeUnixMillis(ts int64) int64 {
	if ts > 0 && ts < 1e11 {
		return ts * 1000
	}
	return ts
}

func lastTouchTime(item Item, now time.Time) time.Time {
	best := normalizeUnixMillis(item.UpdatedAt)
	if c := normalizeUnixMillis(item.CreatedAt); c > best {
		best = c
	}
	if r := normalizeUnixMillis(item.LastRecalledAt); r > best {
		best = r
	}
	if best <= 0 {
		return now
	}
	return time.UnixMilli(best)
}

// EffectiveWeight computes the intuitive [0, 1] composite weight shown in UI
// and applied during recall ranking.
func EffectiveWeight(item Item, now time.Time) (strength float64, weight float64) {
	if item.Tier == TierShadow || item.Status == StatusArchived {
		return clamp01(item.Strength), 0.0
	}
	lastTouch := lastTouchTime(item, now)
	strength = ComputeStrength(now, lastTouch, item.RecallCount, item.Pinned)
	if item.Pinned {
		return 1.0, 1.0
	}
	imp := clamp01(item.Importance)
	if imp == 0 {
		imp = 0.5
	}
	ver := VeracityWeight(item.Veracity)
	tierMult := 1.0
	if item.Tier == TierEpisodic {
		tierMult = DegradeTierWeight(item.DegradeTier)
	}
	// Blend importance and strength gently so high-importance fresh memories
	// clearly stand above low-importance or stale ones.
	raw := (0.45*imp + 0.55*imp*strength) * ver * tierMult
	// Normalize against the upper bound (imp=1, strength=1, ver=1, tier=1 => 1.0).
	return strength, clamp01(raw)
}

// EnrichComputed populates derived display fields (`Strength`, `EffectiveWeight`,
// `TokenEstimate`, `DecayDaysRemaining`) on an Item snapshot.
func EnrichComputed(item *Item, now time.Time) {
	if item == nil {
		return
	}
	if item.DegradeTier <= 0 {
		item.DegradeTier = 1
	}
	if item.Tags == nil {
		item.Tags = []string{}
	}
	strength, eff := EffectiveWeight(*item, now)
	item.Strength = round3(strength)
	item.EffectiveWeight = round3(eff)
	item.TokenEstimate = EstimateTokens(item.Title + "\n" + item.Content)
	lastTouch := lastTouchTime(*item, now)
	item.DecayDaysRemaining = EstimateDecayDaysRemaining(now, lastTouch, item.RecallCount, item.Pinned, item.Tier)
}

// EstimateTokens estimates token count accurately for mixed Chinese + English
// + code text (unlike naive len/4 which severely undercounts CJK).
func EstimateTokens(text string) int {
	if text == "" {
		return 0
	}
	var cjk float64
	var ascii float64
	for _, r := range text {
		if isCJKRune(r) {
			cjk += 1.6
		} else {
			ascii += 0.28
		}
	}
	total := int(math.Ceil(cjk + ascii))
	if total < 1 {
		return 1
	}
	return total
}

// BuildCJKSearchTokens produces a space-delimited token string tailored for
// mixed Chinese + English + code identifiers:
//   - CJK runs emit overlapping bigrams (plus single chars for 1-char runs) so
//     2-char Chinese words ("代理", "权重", "脱敏") match cleanly.
//   - Latin/digit identifiers split on punctuation, `_`, `-`, and camelCase
//     boundaries while keeping the whole lowercased identifier too.
func BuildCJKSearchTokens(title, content string, tags []string) string {
	seen := make(map[string]struct{}, 64)
	var out []string
	add := func(tok string) {
		if tok == "" {
			return
		}
		if _, ok := seen[tok]; ok {
			return
		}
		seen[tok] = struct{}{}
		out = append(out, tok)
	}

	parts := make([]string, 0, 2+len(tags))
	parts = append(parts, title, content)
	parts = append(parts, tags...)
	for _, text := range parts {
		for _, tok := range tokenizeMixed(text) {
			add(tok)
		}
	}
	return strings.Join(out, " ")
}

// LexicalScore scores how strongly a query matches a memory across Chinese
// phrases, CJK bigrams, tags, and code identifiers, returning [0, 1].
func LexicalScore(query, title, content string, tags []string) float64 {
	q := strings.TrimSpace(strings.ToLower(query))
	if q == "" {
		return 0
	}
	qTokens := tokenizeMixed(q)
	if len(qTokens) == 0 {
		return 0
	}

	titleLower := strings.ToLower(title)
	contentLower := strings.ToLower(content)
	tagsLower := strings.ToLower(strings.Join(tags, " "))
	docTokens := make(map[string]struct{}, 64)
	for _, tok := range tokenizeMixed(titleLower + " " + contentLower + " " + tagsLower) {
		docTokens[tok] = struct{}{}
	}

	matched := 0.0
	for _, qt := range qTokens {
		if _, ok := docTokens[qt]; ok {
			matched += 1.0
			continue
		}
		// Partial substring credit for multi-char CJK or code tokens.
		if len([]rune(qt)) >= 2 && (strings.Contains(titleLower, qt) || strings.Contains(contentLower, qt) || strings.Contains(tagsLower, qt)) {
			matched += 0.75
		}
	}

	base := matched / float64(len(qTokens))
	// Exact phrase boost in title / tags / content.
	boost := 0.0
	if strings.Contains(titleLower, q) {
		boost += 0.35
	} else if strings.Contains(tagsLower, q) {
		boost += 0.25
	} else if strings.Contains(contentLower, q) {
		boost += 0.15
	}
	return clamp01(base + boost)
}

func tokenizeMixed(text string) []string {
	var out []string
	var cjkRun []rune
	var wordRun []rune

	flushCJK := func() {
		if len(cjkRun) == 0 {
			return
		}
		if len(cjkRun) == 1 {
			out = append(out, string(cjkRun))
		} else {
			for i := range len(cjkRun) - 1 {
				out = append(out, string(cjkRun[i:i+2]))
			}
			// Also include whole short Chinese terms (<= 4 chars) for exact boost.
			if len(cjkRun) <= 4 {
				out = append(out, string(cjkRun))
			}
		}
		cjkRun = cjkRun[:0]
	}

	flushWord := func() {
		if len(wordRun) == 0 {
			return
		}
		raw := string(wordRun)
		lower := strings.ToLower(raw)
		if len(lower) >= 2 {
			out = append(out, lower)
		}
		// Split snake_case / kebab-case / camelCase parts so "solid-query" or "MemoryStore" match both whole and parts.
		for _, sub := range splitIdentifier(raw) {
			sl := strings.ToLower(sub)
			if len(sl) >= 2 && sl != lower {
				out = append(out, sl)
			}
		}
		wordRun = wordRun[:0]
	}

	for _, r := range text {
		switch {
		case isCJKRune(r):
			flushWord()
			cjkRun = append(cjkRun, r)
		case unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '-':
			flushCJK()
			wordRun = append(wordRun, r)
		default:
			flushCJK()
			flushWord()
		}
	}
	flushCJK()
	flushWord()
	return out
}

func splitIdentifier(raw string) []string {
	var parts []string
	var cur []rune
	var prev rune
	for i, r := range raw {
		if r == '_' || r == '-' {
			if len(cur) > 0 {
				parts = append(parts, string(cur))
				cur = cur[:0]
			}
			prev = 0
			continue
		}
		if i > 0 && unicode.IsUpper(r) && unicode.IsLower(prev) && len(cur) > 0 {
			parts = append(parts, string(cur))
			cur = cur[:0]
		}
		cur = append(cur, r)
		prev = r
	}
	if len(cur) > 0 {
		parts = append(parts, string(cur))
	}
	return parts
}

func isCJKRune(r rune) bool {
	return (r >= 0x4E00 && r <= 0x9FFF) ||
		(r >= 0x3400 && r <= 0x4DBF) ||
		(r >= 0x3040 && r <= 0x30FF) ||
		(r >= 0xAC00 && r <= 0xD7AF)
}

// TruncateRunes slices text cleanly on UTF-8 rune boundaries so Chinese text is
// never corrupted mid-character.
func TruncateRunes(s string, maxRunes int) string {
	if maxRunes <= 0 {
		return ""
	}
	runes := []rune(s)
	if len(runes) <= maxRunes {
		return s
	}
	return strings.TrimSpace(string(runes[:maxRunes])) + "…"
}

// CosineSimilarity computes cosine similarity between two equal-length float32
// vectors in pure Go (returns 0 on mismatched lengths or zero norms).
func CosineSimilarity(a, b []float32) float64 {
	if len(a) == 0 || len(a) != len(b) {
		return 0
	}
	var dot, normA, normB float64
	for i := range a {
		va := float64(a[i])
		vb := float64(b[i])
		dot += va * vb
		normA += va * va
		normB += vb * vb
	}
	if normA == 0 || normB == 0 {
		return 0
	}
	sim := dot / (math.Sqrt(normA) * math.Sqrt(normB))
	if sim < 0 {
		return 0
	}
	if sim > 1 {
		return 1
	}
	return sim
}

// EncodeVector packs float32 slice into compact little-endian bytes for SQLite BLOB.
func EncodeVector(vec []float32) []byte {
	if len(vec) == 0 {
		return nil
	}
	buf := make([]byte, len(vec)*4)
	for i, v := range vec {
		binary.LittleEndian.PutUint32(buf[i*4:], math.Float32bits(v))
	}
	return buf
}

// DecodeVector unpacks little-endian bytes from SQLite BLOB back into float32 slice.
func DecodeVector(raw []byte) []float32 {
	if len(raw) == 0 || len(raw)%4 != 0 {
		return nil
	}
	vec := make([]float32, len(raw)/4)
	for i := range vec {
		vec[i] = math.Float32frombits(binary.LittleEndian.Uint32(raw[i*4:]))
	}
	return vec
}

func clamp01(v float64) float64 {
	if math.IsNaN(v) || v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func round3(v float64) float64 {
	return math.Round(v*1000) / 1000
}
