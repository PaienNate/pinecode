package egress

import (
	"fmt"
	"net/http"
	"path"
	"strings"

	"github.com/PaienNate/pineagent/redact"
)

type activeCredential struct {
	rule        CredentialRule
	placeholder string
}

func (c activeCredential) allows(host, method, urlPath string) bool {
	if len(c.rule.AllowedHosts) == 0 {
		return false
	}
	normHost := strings.ToLower(strings.TrimSpace(strings.TrimSuffix(host, ".")))
	hostOK := false
	for _, pat := range c.rule.AllowedHosts {
		if matchHostPattern(normHost, pat) {
			hostOK = true
			break
		}
	}
	if !hostOK {
		return false
	}
	if len(c.rule.AllowedMethods) > 0 {
		methodOK := false
		for _, m := range c.rule.AllowedMethods {
			if strings.EqualFold(strings.TrimSpace(m), method) {
				methodOK = true
				break
			}
		}
		if !methodOK {
			return false
		}
	}
	if len(c.rule.AllowedPaths) > 0 {
		pathOK := false
		for _, p := range c.rule.AllowedPaths {
			p = strings.TrimSpace(p)
			if p == "" {
				continue
			}
			if p == "*" || strings.HasPrefix(urlPath, p) {
				pathOK = true
				break
			}
			if ok, err := path.Match(p, urlPath); err == nil && ok {
				pathOK = true
				break
			}
		}
		if !pathOK {
			return false
		}
	}
	return true
}

// substituteRequest scans headers and query string for broker placeholders.
// Authorized destinations receive exact substitution with the real secret;
// unauthorized destinations are blocked outright to stop credential exfiltration.
func substituteRequest(req *http.Request, creds []activeCredential) (blocked bool, reason string) {
	if req == nil || len(creds) == 0 {
		return false, ""
	}
	host := req.URL.Hostname()
	if host == "" {
		host = req.Host
		if h, _, ok := strings.Cut(host, ":"); ok {
			host = h
		}
	}
	urlPath := req.URL.Path
	if urlPath == "" {
		urlPath = "/"
	}

	for _, cred := range creds {
		if cred.placeholder == "" || cred.rule.Secret == "" {
			continue
		}
		found := false
		for _, vals := range req.Header {
			for _, v := range vals {
				if strings.Contains(v, cred.placeholder) {
					found = true
					break
				}
			}
			if found {
				break
			}
		}
		if !found && strings.Contains(req.URL.RawQuery, cred.placeholder) {
			found = true
		}
		if !found {
			continue
		}
		if !cred.allows(host, req.Method, urlPath) {
			return true, fmt.Sprintf("credential %s is not authorized for %s %s%s", cred.rule.EnvName, req.Method, host, urlPath)
		}
		for k, vals := range req.Header {
			for i, v := range vals {
				if strings.Contains(v, cred.placeholder) {
					vals[i] = strings.ReplaceAll(v, cred.placeholder, cred.rule.Secret)
				}
			}
			req.Header[k] = vals
		}
		if strings.Contains(req.URL.RawQuery, cred.placeholder) {
			req.URL.RawQuery = strings.ReplaceAll(req.URL.RawQuery, cred.placeholder, cred.rule.Secret)
		}
	}
	return false, ""
}

func brokerRedactionEntries(creds []activeCredential) []redact.SecretEntry {
	entries := make([]redact.SecretEntry, 0, len(creds))
	for _, c := range creds {
		if strings.TrimSpace(c.rule.Secret) == "" {
			continue
		}
		name := c.rule.EnvName
		if name == "" {
			name = c.rule.Name
		}
		entries = append(entries, redact.SecretEntry{
			Name:  name,
			Value: c.rule.Secret,
		})
	}
	return entries
}
