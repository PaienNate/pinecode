package contractimpl

import (
	"fmt"
	"sync"

	"auth/internal/agentconfig"
	"auth/internal/llm"
	"auth/internal/piagent"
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
	// variant is the session's stored model string, which carries a reasoning
	// override applied on top of the model's own settings. It is the session's
	// choice, so it stays in force whichever model a hand-off moves to.
	variant string

	mu      sync.Mutex
	cache   map[string]llm.Provider
	current piagent.ModelRef
}

func newModelResolver(providers []model.ProviderModel, sessionModel string) *modelResolver {
	return &modelResolver{
		providers: providers,
		variant:   sessionModel,
		cache:     make(map[string]llm.Provider),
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
	if built, ok := r.cache[modelResolverKey(ref)]; ok {
		return built, nil
	}

	row, ok := providerByID(r.providers, ref.Provider)
	if !ok {
		return nil, fmt.Errorf("model resolver: no provider row %q", ref.Provider)
	}

	built, err := llm.NewProvider(providerInputFromRow(row, ref.ID, r.settingsFor(row, ref.ID)))
	if err != nil {
		return nil, fmt.Errorf("model resolver: provider %s: %w", row.Name, err)
	}

	r.cache[modelResolverKey(ref)] = built
	return built, nil
}

// seed files a provider that was already built, so the model a turn starts on
// is the very provider the prompt path resolved before the loop, and the common
// case stays on one object.
func (r *modelResolver) seed(ref piagent.ModelRef, provider llm.Provider) {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.current = ref
	r.cache[modelResolverKey(ref)] = provider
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
	r.mu.Unlock()

	provider, err := r.Resolve(ref)
	if err != nil {
		return piagent.ModelRef{}, nil, 0, err
	}

	row, ok := providerByID(r.providers, ref.Provider)
	if !ok {
		return piagent.ModelRef{}, nil, 0, fmt.Errorf("model resolver: no provider row %q", ref.Provider)
	}

	window, _ := effectiveWindow(r.settingsFor(row, ref.ID), row, ref.ID)
	return ref, provider, window, nil
}

// setCurrent moves the recorded model without resolving one.
//
// A hand-off needs it: the fold that follows the switch must measure against the
// target's window, not the model the turn just left, and the next request — the
// one that would otherwise be the first to record it — has not been built yet.
func (r *modelResolver) setCurrent(ref piagent.ModelRef) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.current = ref
}

// settingsFor is the model's stored settings with the session's reasoning
// override on top, which is what the prompt path applies to the starting model.
func (r *modelResolver) settingsFor(row model.ProviderModel, modelID string) agentconfig.ModelSettings {
	settings, _ := agentConfig().ModelSettingsFor(modelReference(row, modelID))
	return applySessionVariant(settings, r.variant)
}

// modelResolverKey identifies a provider-and-model pair. The separator cannot
// appear in either half, so two pairs cannot collide into one cache entry.
func modelResolverKey(ref piagent.ModelRef) string {
	return ref.Provider + "\x00" + ref.ID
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
