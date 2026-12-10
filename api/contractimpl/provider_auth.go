package contractimpl

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"auth/api/contract"
	"auth/internal/agentconfig"
	"auth/internal/config"
	"auth/internal/llm"
	"auth/model"
	"auth/service/provider"
)

const providerAuthLoginMaxAge = 20 * time.Minute

type providerAuthAttempt struct {
	Key           string // "<providerType>:<providerName>"
	ProviderName  string
	ProviderType  string
	Status        string
	Connected     bool
	Error         string
	CreatedAt     time.Time
	KimiIdentity  string
	cancel        context.CancelFunc
	cancelDurable func() error
	paste         *io.PipeWriter
}

func (a *providerAuthAttempt) stop() error {
	if a.cancel != nil {
		a.cancel()
	}
	if a.paste != nil {
		_ = a.paste.Close()
	}
	if a.cancelDurable != nil {
		return a.cancelDurable()
	}
	return nil
}

type providerAuthRegistry struct {
	mu       sync.Mutex
	attempts map[string]*providerAuthAttempt
}

func newProviderAuthRegistry() *providerAuthRegistry {
	return &providerAuthRegistry{attempts: make(map[string]*providerAuthAttempt)}
}

func (r *providerAuthRegistry) register(loginID string, attempt *providerAuthAttempt) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for id, old := range r.attempts {
		stale := time.Since(old.CreatedAt) > providerAuthLoginMaxAge
		if old.Key == attempt.Key || stale {
			if err := old.stop(); err != nil {
				return err
			}
		}
		if stale {
			delete(r.attempts, id)
		}
	}
	r.attempts[loginID] = attempt
	return nil
}

func (r *providerAuthRegistry) cancelFor(key string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	var result error
	for _, attempt := range r.attempts {
		if attempt.Key == key {
			result = errors.Join(result, attempt.stop())
		}
	}
	return result
}

func (r *providerAuthRegistry) get(loginID, key string) *providerAuthAttempt {
	r.mu.Lock()
	defer r.mu.Unlock()
	a := r.attempts[loginID]
	if a == nil || a.Key != key {
		return nil
	}
	return a
}

func (r *providerAuthRegistry) remove(loginID string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.attempts, loginID)
}

func newProviderAuthLoginID() string {
	var raw [18]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return base64.RawURLEncoding.EncodeToString([]byte(time.Now().UTC().Format(time.RFC3339Nano)))
	}
	return base64.RawURLEncoding.EncodeToString(raw[:])
}

func (d Deps) providerAuthLifetime() context.Context {
	if d.Lifetime != nil {
		return d.Lifetime
	}
	return context.Background()
}

// resolveSignInProvider finds a saved row by name (if any) and validates the
// name+type pair so an unsaved draft in the settings dialog can sign in before saving.
func (d Deps) resolveSignInProvider(rawType, rawName string) (string, string, *model.ProviderModel, error) {
	providerType := strings.TrimSpace(rawType)
	switch providerType {
	case "codex", "neuraldeep", "opencode", "devin", "kimi":
	default:
		return "", "", nil, humaBadRequest(fmt.Sprintf("unsupported sign-in provider type: %s", providerType))
	}
	name := strings.TrimSpace(rawName)
	probe := config.ProviderConfig{Name: name, Type: providerType}
	probe.Normalize()
	if err := probe.Validate(); err != nil {
		return "", "", nil, humaBadRequest(err.Error())
	}
	var saved *model.ProviderModel
	if rdb, err := d.rdb(); err == nil {
		if rows, err := provider.List(rdb); err == nil {
			for i := range rows {
				if rows[i].Name == name {
					rowCopy := rows[i]
					saved = &rowCopy
					break
				}
			}
		}
	}
	return providerType, name, saved, nil
}

func (d Deps) providerAuthStatus(in *contract.ProviderAuthStatusRequest) (any, error) {
	providerType, name, saved, err := d.resolveSignInProvider(in.ProviderType, in.ProviderName)
	if err != nil {
		return nil, err
	}
	st, err := d.inspectProviderAuthStatus(providerType, name, saved, in.APIBase, in.Mode, in.Region, in.KimiIdentity)
	if err != nil {
		return nil, err
	}
	return &contract.ProviderAuthStatusResponse{Body: st}, nil
}

func (d Deps) inspectProviderAuthStatus(providerType, name string, saved *model.ProviderModel, apiBase, mode, region, kimiIdentity string) (contract.ProviderAuthStatus, error) {
	home := agentconfig.Home()
	switch providerType {
	case "codex":
		cliLogin := d.codexRowMayUseCLI(name)
		st, err := llm.InspectCodexAuth(config.CodexAuthPath(home, name), cliLogin)
		if err != nil {
			return contract.ProviderAuthStatus{}, huma.Error500InternalServerError(err.Error())
		}
		resp := contract.ProviderAuthStatus{
			Connected: st.Connected,
			Source:    st.Source,
			Account:   st.AccountID,
		}
		if resp.Source == "" {
			resp.Source = "none"
		}
		if !cliLogin && !st.Connected && llm.CodexCLILoginPresent() {
			resp.CLILoginRow = d.codexCLILoginOwner(name)
		}
		return resp, nil

	case "neuraldeep":
		st, err := llm.InspectNeuralDeepAuth(config.NeuralDeepAuthPath(home, name))
		if err != nil {
			return contract.ProviderAuthStatus{}, huma.Error500InternalServerError(err.Error())
		}
		effBase, _ := llm.NormalizeNeuralDeepAPIBase(apiBase)
		if effBase == "" && saved != nil && saved.Type == "neuraldeep" {
			effBase = saved.BaseURL
		}
		resp := contract.ProviderAuthStatus{
			Connected:   st.Connected,
			Masked:      st.Masked,
			Account:     st.KeyName,
			Source:      "none",
			Hub:         st.Hub,
			EndpointHub: llm.NeuralDeepHubFor(effBase),
		}
		switch {
		case saved != nil && saved.Type == "neuraldeep" && strings.TrimSpace(saved.APIKey) != "":
			resp.Source = "api_key"
		case saved != nil && saved.Type == "neuraldeep" && strings.TrimSpace(saved.APIKeyCommand) != "":
			resp.Source = "api_key_command"
		case strings.TrimSpace(os.Getenv(config.ProviderAPIKeyEnvVarName(name))) != "":
			resp.Source = "env"
		case st.Connected:
			resp.Source = "oauth"
		}
		return resp, nil

	case "opencode":
		st, err := llm.InspectOpenCodeAuth(config.OpenCodeAuthPath(home, name))
		if err != nil {
			return contract.ProviderAuthStatus{}, huma.Error500InternalServerError("could not read OpenCode credentials")
		}
		resp := contract.ProviderAuthStatus{
			Connected: st.Connected,
			Account:   st.Organization,
			Masked:    st.Masked,
			Source:    "none",
		}
		switch {
		case saved != nil && saved.Type == "opencode" && strings.TrimSpace(saved.APIKey) != "":
			resp.Source = "api_key"
		case saved != nil && saved.Type == "opencode" && strings.TrimSpace(saved.APIKeyCommand) != "":
			resp.Source = "api_key_command"
		case strings.TrimSpace(os.Getenv(config.ProviderAPIKeyEnvVarName(name))) != "":
			resp.Source = "env"
		case st.Connected && st.Account:
			resp.Source = "oauth"
		case st.Connected:
			resp.Source = "stored_key"
		}
		return resp, nil

	case "devin":
		st, err := llm.InspectDevinAuth(config.DevinAuthPath(home, name), true)
		if err != nil {
			return contract.ProviderAuthStatus{}, huma.Error500InternalServerError("could not read Devin credentials")
		}
		resp := contract.ProviderAuthStatus{
			Connected: st.Connected,
			Source:    st.Source,
			Masked:    st.Masked,
			Account:   st.Email,
		}
		if resp.Source == "" {
			resp.Source = "none"
		}
		switch {
		case saved != nil && saved.Type == "devin" && strings.TrimSpace(saved.APIKey) != "":
			resp.Connected, resp.Source = true, "api_key"
		case saved != nil && saved.Type == "devin" && strings.TrimSpace(saved.APIKeyCommand) != "":
			resp.Connected, resp.Source = true, "api_key_command"
		case strings.TrimSpace(os.Getenv(config.ProviderAPIKeyEnvVarName(name))) != "":
			resp.Connected, resp.Source = true, "env"
		}
		return resp, nil

	case "kimi":
		effMode := strings.TrimSpace(mode)
		effRegion := strings.TrimSpace(region)
		effIdentity := strings.TrimSpace(kimiIdentity)
		if saved != nil && saved.Type == "kimi" {
			if effMode == "" {
				effMode = saved.Mode
			}
			if effRegion == "" {
				effRegion = saved.Region
			}
			if effIdentity == "" {
				effIdentity = saved.KimiIdentity
			}
		}
		if effMode != "" && effMode != "subscription" && effMode != "platform" {
			return contract.ProviderAuthStatus{}, humaBadRequest("invalid kimi mode")
		}
		canonRegion, err := llm.KimiCanonicalRegion(effRegion)
		if err != nil {
			return contract.ProviderAuthStatus{}, humaBadRequest("invalid kimi region")
		}
		if effIdentity != "" && !config.ValidKimiIdentity(effIdentity) {
			return contract.ProviderAuthStatus{}, humaBadRequest("invalid kimi identity")
		}
		source := kimiSubscriptionSource(home, effMode, canonRegion, effIdentity)
		if source == "" {
			source = "none"
		}
		return contract.ProviderAuthStatus{
			Connected: source != "none",
			Source:    source,
		}, nil
	}
	return contract.ProviderAuthStatus{}, humaBadRequest("unsupported provider type")
}

func kimiSubscriptionSource(home, mode, region, identity string) string {
	if mode != "" && mode != "subscription" {
		return ""
	}
	if dir := config.KimiIdentityDir(home, identity); dir != "" {
		cred, state, err := llm.NewKimiCredentialStore(dir).Load(region)
		if err != nil {
			return ""
		}
		if state == llm.KimiCredentialValid {
			if cred.AccessToken != "" && cred.RefreshToken != "" {
				return "managed"
			}
			return ""
		}
		if state != llm.KimiCredentialMissing {
			return ""
		}
	}
	if _, err := llm.ReadKimiCLIAccessToken("subscription", region, false); err == nil {
		return "cli"
	}
	return ""
}

func (d Deps) codexCLILoginOwner(candidate string) string {
	rdb, err := d.rdb()
	if err != nil {
		return candidate
	}
	rows, err := provider.List(rdb)
	if err != nil {
		return candidate
	}
	for _, row := range rows {
		if row.Type == "codex" {
			return row.Name
		}
	}
	return candidate
}

func (d Deps) codexRowMayUseCLI(name string) bool {
	owner := d.codexCLILoginOwner(name)
	return owner == "" || owner == name
}

func (d Deps) providerAuthLogout(ctx context.Context, in *contract.ProviderAuthLogoutRequest) (any, error) {
	providerType, name, saved, err := d.resolveSignInProvider(in.ProviderType, in.ProviderName)
	if err != nil {
		return nil, err
	}
	key := providerType + ":" + name
	if err := d.ProviderAuth.cancelFor(key); err != nil {
		return nil, huma.Error500InternalServerError("could not invalidate provider login")
	}

	home := agentconfig.Home()
	switch providerType {
	case "codex":
		if err := llm.RemoveCodexAuth(config.CodexAuthPath(home, name)); err != nil {
			return nil, huma.Error500InternalServerError("could not remove Codex credentials")
		}
	case "neuraldeep":
		proxy := strings.TrimSpace(in.Proxy)
		if proxy == "" && saved != nil {
			proxy = saved.Proxy
		}
		if _, _, err := config.ParseProxySetting(proxy); err != nil {
			return nil, humaBadRequest(err.Error())
		}
		path := config.NeuralDeepAuthPath(home, name)
		if storedKey, err := llm.LoadNeuralDeepKey(path); err == nil && storedKey != "" {
			st, _ := llm.InspectNeuralDeepAuth(path)
			hub := st.Hub
			if hub == "" && saved != nil {
				hub = llm.NeuralDeepHubFor(saved.BaseURL)
			}
			if _, err := llm.HTTPClientForProviderProxy(proxy); err == nil {
				revokeCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
				_ = llm.RevokeNeuralDeepKey(revokeCtx, hub, storedKey, proxy)
				cancel()
			}
		}
		if err := llm.RemoveNeuralDeepAuth(path); err != nil {
			return nil, huma.Error500InternalServerError("could not remove NeuralDeep credentials")
		}
	case "opencode":
		if err := llm.RemoveOpenCodeAuth(config.OpenCodeAuthPath(home, name)); err != nil {
			return nil, huma.Error500InternalServerError("could not remove OpenCode credentials")
		}
	case "devin":
		if err := llm.RemoveDevinAuth(config.DevinAuthPath(home, name)); err != nil {
			return nil, huma.Error500InternalServerError("could not remove Devin credentials")
		}
	case "kimi":
		effMode := strings.TrimSpace(in.Mode)
		effRegion := strings.TrimSpace(in.Region)
		effIdentity := strings.TrimSpace(in.KimiIdentity)
		if saved != nil && saved.Type == "kimi" {
			if effMode == "" {
				effMode = saved.Mode
			}
			if effRegion == "" {
				effRegion = saved.Region
			}
			if effIdentity == "" {
				effIdentity = saved.KimiIdentity
			}
		}
		if effMode != "" && effMode != "subscription" {
			return nil, humaBadRequest("Kimi logout requires subscription mode")
		}
		canonRegion, err := llm.KimiCanonicalRegion(effRegion)
		if err != nil {
			return nil, humaBadRequest("invalid kimi region")
		}
		dir := config.KimiIdentityDir(home, effIdentity)
		if dir == "" {
			return nil, humaBadRequest("Kimi managed identity required")
		}
		if err := llm.NewKimiCredentialStore(dir).Remove(canonRegion); err != nil {
			return nil, huma.Error500InternalServerError("could not remove Kimi credentials")
		}
	}

	st, err := d.inspectProviderAuthStatus(providerType, name, saved, "", in.Mode, in.Region, in.KimiIdentity)
	if err != nil {
		return nil, err
	}
	return &contract.ProviderAuthLogoutResponse{Body: st}, nil
}

func (d Deps) providerAuthDeviceStart(ctx context.Context, in *contract.ProviderAuthDeviceStartRequest) (any, error) {
	providerType, name, saved, err := d.resolveSignInProvider(in.ProviderType, in.ProviderName)
	if err != nil {
		return nil, err
	}

	proxy := ""
	if saved != nil {
		proxy = saved.Proxy
	}
	if in.Body.Proxy != nil {
		proxy = strings.TrimSpace(*in.Body.Proxy)
	}
	if _, _, err := config.ParseProxySetting(proxy); err != nil {
		return nil, humaBadRequest(err.Error())
	}

	switch providerType {
	case "codex":
		return d.startCodexDeviceLogin(ctx, name, proxy)
	case "neuraldeep":
		apiBase := ""
		if saved != nil && saved.Type == "neuraldeep" {
			apiBase = saved.BaseURL
		}
		if in.Body.APIBase != nil && strings.TrimSpace(*in.Body.APIBase) != "" {
			norm, ok := llm.NormalizeNeuralDeepAPIBase(*in.Body.APIBase)
			if !ok {
				return nil, humaBadRequest(fmt.Sprintf("apiBase %q is not a NeuralDeep endpoint; use one of %s",
					strings.TrimSpace(*in.Body.APIBase), strings.Join(llm.NeuralDeepAPIBases(), ", ")))
			}
			apiBase = norm
		}
		return d.startNeuralDeepDeviceLogin(ctx, name, apiBase, proxy)
	case "opencode":
		return d.startOpenCodeDeviceLogin(ctx, name, proxy)
	case "devin":
		return d.startDevinDeviceLogin(ctx, name, proxy)
	case "kimi":
		mode := derefString(in.Body.Mode)
		region := derefString(in.Body.Region)
		identity := derefString(in.Body.KimiIdentity)
		if saved != nil && saved.Type == "kimi" {
			if mode == "" {
				mode = saved.Mode
			}
			if region == "" {
				region = saved.Region
			}
			if identity == "" {
				identity = saved.KimiIdentity
			}
		}
		return d.startKimiDeviceLogin(ctx, name, mode, region, identity, proxy)
	}
	return nil, humaBadRequest("unsupported provider type")
}

func (d Deps) startCodexDeviceLogin(ctx context.Context, name, proxy string) (any, error) {
	client, err := llm.HTTPClientForProviderProxy(proxy)
	if err != nil {
		return nil, humaBadRequest(err.Error())
	}
	loginID := newProviderAuthLoginID()
	waitCtx, cancel := context.WithCancel(d.providerAuthLifetime())
	attempt := &providerAuthAttempt{
		Key:          "codex:" + name,
		ProviderName: name,
		ProviderType: "codex",
		Status:       "pending",
		CreatedAt:    time.Now(),
		cancel:       cancel,
	}
	if err := d.ProviderAuth.register(loginID, attempt); err != nil {
		cancel()
		return nil, huma.Error500InternalServerError("could not invalidate provider login")
	}

	startCtx, stopStart := context.WithCancel(ctx)
	defer stopStart()
	stopOnCancel := context.AfterFunc(waitCtx, stopStart)
	defer stopOnCancel()

	login, err := llm.StartCodexDeviceLogin(startCtx, llm.CodexIssuerURL, client)
	superseded := waitCtx.Err() != nil
	if err != nil || superseded {
		cancel()
		d.ProviderAuth.remove(loginID)
		if superseded {
			return nil, huma.Error409Conflict("Codex sign-in superseded before the issuer answered")
		}
		return nil, huma.Error502BadGateway(err.Error())
	}

	authPath := config.CodexAuthPath(agentconfig.Home(), name)
	go func() {
		defer cancel()
		err := llm.CompleteCodexDeviceLoginWith(waitCtx, llm.CodexIssuerURL, client, login, func(pCtx context.Context, credential []byte) error {
			d.ProviderAuth.mu.Lock()
			defer d.ProviderAuth.mu.Unlock()
			if err := pCtx.Err(); err != nil {
				return fmt.Errorf("codex auth: login cancelled before the credential was stored: %w", err)
			}
			if err := llm.SaveCodexAuthFile(authPath, credential); err != nil {
				return err
			}
			attempt.Status = "completed"
			attempt.Connected = true
			return nil
		})
		if err != nil {
			d.ProviderAuth.mu.Lock()
			defer d.ProviderAuth.mu.Unlock()
			if attempt.Status == "pending" {
				attempt.Status = "failed"
				attempt.Error = err.Error()
			}
		}
	}()

	return &contract.ProviderAuthDeviceStartResponse{
		Body: contract.ProviderAuthDeviceResponse{
			LoginID:         loginID,
			VerificationURL: login.VerificationURL,
			UserCode:        login.UserCode,
			Status:          "pending",
		},
	}, nil
}

func (d Deps) startNeuralDeepDeviceLogin(ctx context.Context, name, apiBase, proxy string) (any, error) {
	client, err := llm.HTTPClientForProviderProxy(proxy)
	if err != nil {
		return nil, humaBadRequest(err.Error())
	}
	hub := llm.NeuralDeepHubFor(apiBase)
	label := llm.NeuralDeepDeviceLabel(name)
	loginID := newProviderAuthLoginID()
	waitCtx, cancel := context.WithCancel(d.providerAuthLifetime())
	attempt := &providerAuthAttempt{
		Key:          "neuraldeep:" + name,
		ProviderName: name,
		ProviderType: "neuraldeep",
		Status:       "pending",
		CreatedAt:    time.Now(),
		cancel:       cancel,
	}
	if err := d.ProviderAuth.register(loginID, attempt); err != nil {
		cancel()
		return nil, huma.Error500InternalServerError("could not invalidate provider login")
	}

	startCtx, stopStart := context.WithCancel(ctx)
	defer stopStart()
	stopOnCancel := context.AfterFunc(waitCtx, stopStart)
	defer stopOnCancel()

	login, err := llm.StartNeuralDeepDeviceLogin(startCtx, hub, client, label)
	superseded := waitCtx.Err() != nil
	if err != nil || superseded {
		cancel()
		d.ProviderAuth.remove(loginID)
		if superseded {
			return nil, huma.Error409Conflict("NeuralDeep sign-in superseded before the hub answered")
		}
		return nil, huma.Error502BadGateway(err.Error())
	}

	authPath := config.NeuralDeepAuthPath(agentconfig.Home(), name)
	go func() {
		defer cancel()
		_, err := llm.CompleteNeuralDeepDeviceLoginWith(waitCtx, hub, client, login, func(pCtx context.Context, key string) error {
			d.ProviderAuth.mu.Lock()
			defer d.ProviderAuth.mu.Unlock()
			if err := pCtx.Err(); err != nil {
				return fmt.Errorf("neuraldeep auth: login cancelled before the key was stored: %w", err)
			}
			if err := llm.SaveNeuralDeepAuth(authPath, key, hub, llm.NeuralDeepClientID, label); err != nil {
				return err
			}
			attempt.Status = "completed"
			attempt.Connected = true
			return nil
		})
		if err != nil {
			d.ProviderAuth.mu.Lock()
			defer d.ProviderAuth.mu.Unlock()
			if attempt.Status == "pending" {
				attempt.Status = "failed"
				attempt.Error = err.Error()
			}
		}
	}()

	return &contract.ProviderAuthDeviceStartResponse{
		Body: contract.ProviderAuthDeviceResponse{
			LoginID:         loginID,
			VerificationURL: login.VerificationTarget(),
			UserCode:        login.UserCode,
			Status:          "pending",
		},
	}, nil
}

func (d Deps) startOpenCodeDeviceLogin(ctx context.Context, name, proxy string) (any, error) {
	loginID := newProviderAuthLoginID()
	waitCtx, cancel := context.WithCancel(d.providerAuthLifetime())
	attempt := &providerAuthAttempt{
		Key:          "opencode:" + name,
		ProviderName: name,
		ProviderType: "opencode",
		Status:       "pending",
		CreatedAt:    time.Now(),
		cancel:       cancel,
	}
	if err := d.ProviderAuth.register(loginID, attempt); err != nil {
		cancel()
		return nil, huma.Error500InternalServerError("could not invalidate provider login")
	}

	startCtx, stopStart := context.WithCancel(ctx)
	defer stopStart()
	stopOnCancel := context.AfterFunc(waitCtx, stopStart)
	defer stopOnCancel()

	login, err := llm.StartOpenCodeDeviceLogin(startCtx, proxy)
	superseded := waitCtx.Err() != nil
	if err != nil || superseded {
		cancel()
		d.ProviderAuth.remove(loginID)
		if superseded {
			return nil, huma.Error409Conflict("OpenCode sign-in superseded")
		}
		return nil, huma.Error502BadGateway(llm.RedactOpenCodeSecrets(err.Error()))
	}

	authPath := config.OpenCodeAuthPath(agentconfig.Home(), name)
	go func() {
		defer cancel()
		err := login.WaitWith(waitCtx, func(pCtx context.Context, credential []byte) error {
			d.ProviderAuth.mu.Lock()
			defer d.ProviderAuth.mu.Unlock()
			if err := pCtx.Err(); err != nil {
				return err
			}
			if err := llm.SaveOpenCodeAuthFile(authPath, credential); err != nil {
				return err
			}
			attempt.Status = "completed"
			attempt.Connected = true
			return nil
		})
		if err != nil {
			d.ProviderAuth.mu.Lock()
			defer d.ProviderAuth.mu.Unlock()
			if attempt.Status == "pending" {
				attempt.Status = "failed"
				attempt.Error = llm.RedactOpenCodeSecrets(err.Error())
			}
		}
	}()

	return &contract.ProviderAuthDeviceStartResponse{
		Body: contract.ProviderAuthDeviceResponse{
			LoginID:         loginID,
			VerificationURL: login.URL,
			UserCode:        login.UserCode,
			Status:          "pending",
		},
	}, nil
}

func (d Deps) startDevinDeviceLogin(ctx context.Context, name, proxy string) (any, error) {
	loginID := newProviderAuthLoginID()
	waitCtx, cancel := context.WithCancel(d.providerAuthLifetime())
	pr, pw := io.Pipe()
	attempt := &providerAuthAttempt{
		Key:          "devin:" + name,
		ProviderName: name,
		ProviderType: "devin",
		Status:       "pending",
		CreatedAt:    time.Now(),
		cancel:       cancel,
		paste:        pw,
	}
	if err := d.ProviderAuth.register(loginID, attempt); err != nil {
		cancel()
		_ = pr.Close()
		_ = pw.Close()
		return nil, huma.Error500InternalServerError("could not invalidate provider login")
	}

	authPath := config.DevinAuthPath(agentconfig.Home(), name)
	promptCh := make(chan llm.DevinLoginPrompt, 1)
	doneCh := make(chan error, 1)
	go func() {
		defer cancel()
		defer func() { _ = pr.Close(); _ = pw.Close() }()
		_, err := llm.DevinSignIn(waitCtx, proxy, authPath, llm.DevinSignInOptions{
			OnPrompt: func(prompt llm.DevinLoginPrompt) { promptCh <- prompt },
			Paste:    pr,
			OnPasteRejected: func(reason string) {
				d.ProviderAuth.mu.Lock()
				defer d.ProviderAuth.mu.Unlock()
				if attempt.Status == "pending" {
					attempt.Error = reason
				}
			},
			BeforeStore: func() (func(), error) {
				d.ProviderAuth.mu.Lock()
				if err := waitCtx.Err(); err != nil {
					d.ProviderAuth.mu.Unlock()
					return nil, err
				}
				if d.ProviderAuth.attempts[loginID] != attempt {
					d.ProviderAuth.mu.Unlock()
					return nil, errors.New("devin sign-in superseded")
				}
				return d.ProviderAuth.mu.Unlock, nil
			},
		})
		d.ProviderAuth.mu.Lock()
		attempt.paste = nil
		switch {
		case err != nil:
			if attempt.Status == "pending" {
				attempt.Status = "failed"
				attempt.Error = err.Error()
			}
		case waitCtx.Err() != nil:
			if attempt.Status == "pending" {
				attempt.Status = "failed"
				attempt.Error = waitCtx.Err().Error()
			}
		default:
			attempt.Status = "completed"
			attempt.Connected = true
			attempt.Error = ""
		}
		d.ProviderAuth.mu.Unlock()
		doneCh <- err
	}()

	timer := time.NewTimer(15 * time.Second)
	defer timer.Stop()
	select {
	case prompt := <-promptCh:
		return &contract.ProviderAuthDeviceStartResponse{
			Body: contract.ProviderAuthDeviceResponse{
				LoginID:         loginID,
				VerificationURL: prompt.AuthURL,
				Status:          "pending",
			},
		}, nil
	case err := <-doneCh:
		cancel()
		d.ProviderAuth.remove(loginID)
		if err == nil {
			err = errors.New("devin sign-in ended before its browser prompt")
		}
		return nil, huma.Error502BadGateway(err.Error())
	case <-ctx.Done():
		cancel()
		return nil, ctx.Err()
	case <-timer.C:
		cancel()
		return nil, huma.Error504GatewayTimeout("Devin sign-in did not start")
	}
}

func (d Deps) startKimiDeviceLogin(ctx context.Context, name, mode, region, identity, proxy string) (any, error) {
	if mode != "" && mode != "subscription" {
		return nil, humaBadRequest("Kimi device login requires subscription mode")
	}
	canonRegion, err := llm.KimiCanonicalRegion(region)
	if err != nil {
		return nil, humaBadRequest("invalid kimi region")
	}
	if identity == "" {
		identity, err = config.NewKimiIdentity()
		if err != nil {
			return nil, huma.Error500InternalServerError("could not create Kimi identity")
		}
	}
	if !config.ValidKimiIdentity(identity) {
		return nil, humaBadRequest("invalid kimi identity")
	}
	dir := config.KimiIdentityDir(agentconfig.Home(), identity)
	if dir == "" {
		return nil, humaBadRequest("invalid kimi credential directory")
	}

	loginID := newProviderAuthLoginID()
	waitCtx, cancel := context.WithCancel(d.providerAuthLifetime())
	attempt := &providerAuthAttempt{
		Key:          "kimi:" + name,
		ProviderName: name,
		ProviderType: "kimi",
		KimiIdentity: identity,
		Status:       "pending",
		CreatedAt:    time.Now(),
		cancel:       cancel,
	}
	if err := d.ProviderAuth.register(loginID, attempt); err != nil {
		cancel()
		return nil, huma.Error500InternalServerError("could not invalidate Kimi login")
	}

	startCtx, stopStart := context.WithCancel(ctx)
	defer stopStart()
	stopOnCancel := context.AfterFunc(waitCtx, stopStart)
	defer stopOnCancel()

	store := llm.NewKimiCredentialStore(dir)
	durableAttempt, err := store.BeginLogin(startCtx, canonRegion)
	if err != nil {
		cancel()
		d.ProviderAuth.remove(loginID)
		return nil, huma.Error500InternalServerError(err.Error())
	}
	cancelDurable := func() error {
		cCtx, cCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cCancel()
		cErr := store.CancelLogin(cCtx, canonRegion, durableAttempt)
		if errors.Is(cErr, llm.ErrKimiLoginAttemptStale) {
			return nil
		}
		return cErr
	}

	device, err := llm.StartKimiDeviceLogin(startCtx, canonRegion, proxy)
	superseded := waitCtx.Err() != nil
	if err != nil || superseded {
		cancel()
		_ = cancelDurable()
		d.ProviderAuth.remove(loginID)
		if superseded {
			return nil, huma.Error409Conflict("Kimi login superseded")
		}
		return nil, huma.Error502BadGateway(err.Error())
	}

	d.ProviderAuth.mu.Lock()
	if waitCtx.Err() != nil {
		attempt.cancelDurable = cancelDurable
		_ = cancelDurable()
		d.ProviderAuth.mu.Unlock()
		return nil, huma.Error409Conflict("Kimi login superseded")
	}
	attempt.cancelDurable = cancelDurable
	d.ProviderAuth.mu.Unlock()

	go func() {
		defer cancel()
		token, waitErr := device.Wait(waitCtx)
		if waitErr != nil {
			_ = cancelDurable()
			d.ProviderAuth.mu.Lock()
			defer d.ProviderAuth.mu.Unlock()
			if attempt.Status == "pending" {
				attempt.Status = "failed"
				attempt.Error = "Kimi login failed or was cancelled"
			}
			return
		}
		if err := waitCtx.Err(); err != nil {
			_ = cancelDurable()
			d.ProviderAuth.mu.Lock()
			defer d.ProviderAuth.mu.Unlock()
			if attempt.Status == "pending" {
				attempt.Status = "failed"
				attempt.Error = "Kimi login was cancelled"
			}
			return
		}
		saveErr := store.CompleteLogin(waitCtx, canonRegion, durableAttempt, llm.KimiCredential{
			AccessToken:  token.AccessToken,
			RefreshToken: token.RefreshToken,
			ExpiresAt:    token.ExpiresAt,
			ExpiresIn:    token.ExpiresIn,
			DeviceID:     token.DeviceID,
		})
		d.ProviderAuth.mu.Lock()
		defer d.ProviderAuth.mu.Unlock()
		if saveErr != nil {
			attempt.Status = "failed"
			attempt.Error = saveErr.Error()
			return
		}
		attempt.Status = "completed"
		attempt.Connected = true
	}()

	return &contract.ProviderAuthDeviceStartResponse{
		Body: contract.ProviderAuthDeviceResponse{
			LoginID:         loginID,
			VerificationURL: device.URL,
			UserCode:        device.UserCode,
			Status:          "pending",
			Connected:       false,
			KimiIdentity:    identity,
			Region:          canonRegion,
			Mode:            "subscription",
		},
	}, nil
}

func (d Deps) providerAuthDevicePoll(in *contract.ProviderAuthDevicePollRequest) (any, error) {
	providerType, name, saved, err := d.resolveSignInProvider(in.ProviderType, in.ProviderName)
	if err != nil {
		return nil, err
	}
	key := providerType + ":" + name
	d.ProviderAuth.mu.Lock()
	attempt := d.ProviderAuth.attempts[in.LoginID]
	if attempt == nil || attempt.Key != key {
		d.ProviderAuth.mu.Unlock()
		return nil, humaNotFound("unknown provider login")
	}
	resp := contract.ProviderAuthDeviceResponse{
		Status:    attempt.Status,
		Connected: attempt.Connected,
		Error:     attempt.Error,
	}
	if providerType == "kimi" {
		saveRequired := attempt.Connected && (saved == nil || attempt.KimiIdentity == "" || saved.KimiIdentity != attempt.KimiIdentity || saved.Type != "kimi")
		resp.SaveRequired = saveRequired
		resp.KimiIdentity = attempt.KimiIdentity
		if saveRequired {
			resp.Connected = false
		}
	}
	d.ProviderAuth.mu.Unlock()
	return &contract.ProviderAuthDevicePollResponse{Body: resp}, nil
}

func (d Deps) providerAuthDeviceCancel(in *contract.ProviderAuthDeviceCancelRequest) (any, error) {
	providerType, name, _, err := d.resolveSignInProvider(in.ProviderType, in.ProviderName)
	if err != nil {
		return nil, err
	}
	key := providerType + ":" + name
	d.ProviderAuth.mu.Lock()
	attempt := d.ProviderAuth.attempts[in.LoginID]
	if attempt == nil || attempt.Key != key {
		d.ProviderAuth.mu.Unlock()
		return nil, humaNotFound("unknown provider login")
	}
	stopErr := attempt.stop()
	delete(d.ProviderAuth.attempts, in.LoginID)
	d.ProviderAuth.mu.Unlock()
	if stopErr != nil {
		return nil, huma.Error500InternalServerError("could not invalidate provider login")
	}
	out := &contract.ProviderAuthDeviceCancelResponse{}
	out.Body.Cancelled = true
	return out, nil
}

func (d Deps) providerAuthDevicePaste(in *contract.ProviderAuthDevicePasteRequest) (any, error) {
	providerType, name, _, err := d.resolveSignInProvider(in.ProviderType, in.ProviderName)
	if err != nil {
		return nil, err
	}
	if providerType != "devin" {
		return nil, humaBadRequest("paste callback is only supported for devin sign-in")
	}
	rawURL := strings.TrimSpace(in.Body.URL)
	if rawURL == "" {
		return nil, humaBadRequest("url is required")
	}
	key := providerType + ":" + name
	d.ProviderAuth.mu.Lock()
	attempt := d.ProviderAuth.attempts[in.LoginID]
	if attempt == nil || attempt.Key != key {
		d.ProviderAuth.mu.Unlock()
		return nil, humaNotFound("unknown Devin login")
	}
	if attempt.Status != "pending" || attempt.paste == nil {
		d.ProviderAuth.mu.Unlock()
		return nil, huma.Error409Conflict("Devin login is not waiting for a callback")
	}
	paste := attempt.paste
	attempt.Error = ""
	d.ProviderAuth.mu.Unlock()

	if _, err := io.WriteString(paste, rawURL+"\n"); err != nil {
		return nil, huma.Error409Conflict("Devin login is no longer waiting for a callback")
	}
	return &contract.ProviderAuthDevicePasteResponse{
		Body: contract.ProviderAuthDeviceResponse{Status: "pending"},
	}, nil
}
