package contractimpl

import (
	"fmt"
	"strings"
	"sync"

	piagent "github.com/PaienNate/pineagent"

	"auth/internal/host/agentconfig"
	"auth/internal/llm"
	"auth/internal/llm/models"
	"auth/model"
)

// modelResolver builds the provider a model reference names, and remembers what
// it built.
//
// The agent loop may swap the model at a turn boundary, so the provider seam
// cannot be handed the one provider resolved at prompt start: it is handed this,
// and the reference it receives is the model the next request is really going
// to. Everything that decides where a request lands — base URL, credential, wire
// API, reasoning level — hangs off the provider row, so resolving per reference
// is the only way a swap can be honest. A seam that ignored its argument would
// change the model's name on the wire while the request kept going to the old
// endpoint.
type modelResolver struct {
	providers []model.ProviderModel

	mu              sync.Mutex
	cache           map[string]llm.Provider
	current         piagent.ModelRef
	thinking        string
	windowOverrides map[string]int
	onFallback      func(from, to string, err error)
	// session is the conversation every provider this resolver builds runs for,
	// stamped on the input so an opencode row sends it (and its project and
	// parent) on the wire. Nil is a call that is not a conversation.
	session *model.SessionModel
}

// setSession names the conversation the resolver builds providers for. Call it
// once, before the first Resolve.
func (r *modelResolver) setSession(session *model.SessionModel) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.session = session
}

func newModelResolver(providers []model.ProviderModel, sessionModel string) *modelResolver {
	return &modelResolver{
		providers:       providers,
		thinking:        sessionModelVariant(sessionModel),
		cache:           make(map[string]llm.Provider),
		windowOverrides: make(map[string]int),
	}
}

// Resolve returns the provider for one model reference.
//
// The loop calls it before every request, so it also records the reference as
// the turn's current model: that recording is how the compaction threshold and
// the overflow path learn that a hand-off moved the turn.
func (r *modelResolver) Resolve(ref piagent.ModelRef) (llm.Provider, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.current = ref
	key := modelResolverKey(ref, r.thinking)
	if built, ok := r.cache[key]; ok {
		return built, nil
	}

	row, ok := providerByID(r.providers, ref.Provider)
	if !ok {
		return nil, fmt.Errorf("model resolver: no provider row %q", ref.Provider)
	}

	settings := r.settingsFor(row, ref.ID, r.thinking)
	built, err := llm.NewProvider(withSessionIdentity(providerInputFromRow(row, ref.ID, settings), r.session))
	if err != nil {
		return nil, fmt.Errorf("model resolver: provider %s: %w", row.Name, err)
	}

	wrapped := r.wrapWithFallbacks(row, ref.ID, settings, built)
	r.cache[key] = wrapped
	return wrapped, nil
}

// setOnFallback registers a callback notified whenever a fallback chain moves
// from one candidate model to the next.
func (r *modelResolver) setOnFallback(fn func(from, to string, err error)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.onFallback = fn
}

// wrapWithFallbacks wraps primary in llm.NewFallbackChain when the model's
// configured FallbackModels list names valid backup models.
func (r *modelResolver) wrapWithFallbacks(primaryRow model.ProviderModel, primaryModelID string, primarySettings agentconfig.ModelSettings, primary llm.Provider) llm.Provider {
	if len(primarySettings.FallbackModels) == 0 {
		return primary
	}
	primaryRef := modelReference(primaryRow, primaryModelID)
	seen := map[string]bool{primaryRef: true}
	candidates := []llm.FallbackCandidate{{Provider: primary, Model: primaryRef}}
	for _, raw := range primarySettings.FallbackModels {
		ref := strings.TrimSpace(raw)
		if ref == "" || seen[ref] {
			continue
		}
		fbRow, fbModelID, err := resolveTeamModel(r.providers, ref)
		if err != nil || !fbRow.Enabled {
			continue
		}
		canonRef := modelReference(fbRow, fbModelID)
		if seen[canonRef] {
			continue
		}
		seen[ref] = true
		seen[canonRef] = true
		fbSettings := r.settingsFor(fbRow, fbModelID, "")
		fbProvider, err := llm.NewProvider(withSessionIdentity(providerInputFromRow(fbRow, fbModelID, fbSettings), r.session))
		if err != nil {
			continue
		}
		candidates = append(candidates, llm.FallbackCandidate{Provider: fbProvider, Model: canonRef})
	}
	if len(candidates) <= 1 {
		return primary
	}
	return llm.NewFallbackChain(candidates, r.onFallback)
}

// seed files a provider that was already built, so the model a turn starts on
// is the very provider the prompt path resolved before the loop, and the common
// case stays on one object.
func (r *modelResolver) seed(ref piagent.ModelRef, provider llm.Provider) {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.current = ref
	r.cache[modelResolverKey(ref, r.thinking)] = provider
}

// target is the model the turn is on now, together with the provider and the
// context window a fold against it needs.
//
// Everything a fold measures — which endpoint summarizes, which model it names,
// and how much room there is — follows from the current reference rather than
// from values captured at prompt start, because a hand-off may have moved it.
func (r *modelResolver) target() (piagent.ModelRef, llm.Provider, int, error) {
	r.mu.Lock()
	ref := r.current
	thinking := r.thinking
	override := r.windowOverrides[ref.Provider+"\x00"+ref.ID]
	r.mu.Unlock()

	provider, err := r.Resolve(ref)
	if err != nil {
		return piagent.ModelRef{}, nil, 0, err
	}

	row, ok := providerByID(r.providers, ref.Provider)
	if !ok {
		return piagent.ModelRef{}, nil, 0, fmt.Errorf("model resolver: no provider row %q", ref.Provider)
	}

	window, _ := effectiveWindow(r.settingsFor(row, ref.ID, thinking), row, ref.ID)
	if override > 0 {
		window = override
	}
	return ref, provider, window, nil
}

// setWindowOverride records a context window override (such as a team lead's
// ContextWindowOverride) for a specific model reference so mid-turn compaction
// measures against it instead of falling back to model defaults.
func (r *modelResolver) setWindowOverride(ref piagent.ModelRef, window int) {
	if window <= 0 {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.windowOverrides == nil {
		r.windowOverrides = make(map[string]int)
	}
	r.windowOverrides[ref.Provider+"\x00"+ref.ID] = window
}

// setCurrentTarget moves both the recorded model and its reasoning override so
// mid-turn handoffs (including same-model thinking changes) resolve a provider
// configured with the target's thinking level instead of the planner's.
func (r *modelResolver) setCurrentTarget(ref piagent.ModelRef, thinking string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.current = ref
	r.thinking = thinking
}

// settingsFor is the model's stored settings with an optional reasoning
// override on top.
func (r *modelResolver) settingsFor(row model.ProviderModel, modelID, override string) agentconfig.ModelSettings {
	settings, _ := agentConfig().ModelSettingsFor(modelReference(row, modelID))
	return applyThinkingOverride(settings, override)
}

func applyThinkingOverride(settings agentconfig.ModelSettings, variant string) agentconfig.ModelSettings {
	if variant == "" || variant == "inherit" {
		return settings
	}
	settings.ReasoningDefault = variant
	return settings
}

// modelResolverKey identifies a provider, model, and reasoning-override triple.
// The separator cannot appear in any component, so distinct thinking levels on
// the same model never collide into one cached provider.
func modelResolverKey(ref piagent.ModelRef, thinking string) string {
	return ref.Provider + "\x00" + ref.ID + "\x00" + thinking
}

// imageRefusal reports why the turn's current model cannot be shown a picture,
// or nil when it accepts image inputs. Matches the multimodal capability rule
// advertised in modelDTO so tool-returned images cannot poison a text-only
// session with permanent HTTP 400 errors.
func (r *modelResolver) imageRefusal() error {
	r.mu.Lock()
	ref := r.current
	thinking := r.thinking
	r.mu.Unlock()

	if ref.ID == "" || ref.API == "acp" {
		return nil
	}
	row, ok := providerByID(r.providers, ref.Provider)
	if !ok {
		return nil
	}
	settings := r.settingsFor(row, ref.ID, thinking)
	if settings.Multimodal {
		return nil
	}
	limits, ok := models.Lookup(ref.ID)
	if !ok {
		limits, _ = models.Estimate(ref.ID)
	}
	if limits.Multimodal {
		return nil
	}
	return fmt.Errorf("the session's model %s does not read images (enable multimodal in model settings if it supports vision)", ref.ID)
}

// providerByID finds a provider row by the id a model reference carries.
func providerByID(rows []model.ProviderModel, id string) (model.ProviderModel, bool) {
	for _, row := range rows {
		if row.ID == id {
			return row, true
		}
	}
	return model.ProviderModel{}, false
}
