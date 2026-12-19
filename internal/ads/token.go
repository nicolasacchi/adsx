package ads

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/nicolasacchi/clicore/cierrors"
	"github.com/nicolasacchi/clicore/redact"
)

// DefaultTokenURL is Google's OAuth2 token endpoint.
const DefaultTokenURL = "https://oauth2.googleapis.com/token"

// TokenSource performs the OAuth2 refresh-token grant and caches the access
// token in memory until shortly before it expires. It uses its own HTTP client:
// the token endpoint is the one non-API host adsx talks to.
type TokenSource struct {
	creds Credentials
	url   string
	http  *http.Client

	mu     sync.Mutex
	token  string
	expiry time.Time
	now    func() time.Time
}

// NewTokenSource builds a source. tokenURL and hc may be empty/nil.
func NewTokenSource(c Credentials, tokenURL string, hc *http.Client) *TokenSource {
	if tokenURL == "" {
		tokenURL = DefaultTokenURL
	}
	// Never follow a redirect: it would replay the form body (client secret
	// and refresh token) to another host. A caller's client is copied, so
	// the policy holds for it too and the caller's value is left alone.
	if hc == nil {
		hc = &http.Client{Timeout: 30 * time.Second}
	} else {
		c := *hc
		hc = &c
	}
	hc.CheckRedirect = noRedirect
	return &TokenSource{creds: c, url: tokenURL, http: hc, now: time.Now}
}

// Token returns a valid access token, refreshing it when needed.
func (t *TokenSource) Token(ctx context.Context) (string, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.token != "" && t.now().Before(t.expiry.Add(-time.Minute)) {
		return t.token, nil
	}
	form := url.Values{
		"grant_type":    {"refresh_token"},
		"client_id":     {t.creds.ClientID},
		"client_secret": {t.creds.ClientSecret},
		"refresh_token": {t.creds.RefreshToken},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, t.url, strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := t.http.Do(req)
	if err != nil {
		return "", fmt.Errorf("token request: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		// Status 401 so the exit code is the auth one (2), like every other
		// token failure; the real code is in the detail.
		return "", &cierrors.APIError{Status: http.StatusUnauthorized, Kind: "auth_failed",
			Detail: fmt.Sprintf("token endpoint answered with a redirect (HTTP %d); refusing to follow it", resp.StatusCode),
			Hint:   "check the token URL; adsx never sends credentials to a redirect target"}
	}
	if resp.StatusCode != http.StatusOK {
		return "", tokenError(resp.StatusCode, body)
	}
	var out struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int    `json:"expires_in"`
	}
	if err := json.Unmarshal(body, &out); err != nil || out.AccessToken == "" {
		return "", fmt.Errorf("token response has no access_token")
	}
	t.token = out.AccessToken
	t.expiry = t.now().Add(time.Duration(out.ExpiresIn) * time.Second)
	return t.token, nil
}

// Invalidate drops the cached token (after a 401).
func (t *TokenSource) Invalidate() {
	t.mu.Lock()
	t.token = ""
	t.mu.Unlock()
}

func tokenError(status int, body []byte) error {
	var e struct {
		Error       string `json:"error"`
		Description string `json:"error_description"`
	}
	_ = json.Unmarshal(body, &e)
	detail := "token grant failed"
	if e.Error != "" {
		detail += ": " + e.Error
		if e.Description != "" {
			detail += " (" + redact.Body([]byte(e.Description)) + ")"
		}
	} else {
		detail += fmt.Sprintf(": HTTP %d", status)
	}
	hint := ""
	switch e.Error {
	case "invalid_grant":
		hint = "the refresh token is expired or revoked: issue a new one"
	case "invalid_client", "unauthorized_client":
		hint = "check client_id and client_secret in the credentials file"
	}
	if status >= 500 || status == 429 {
		return &cierrors.APIError{Status: status, Kind: cierrors.KindForStatus(status), Detail: detail}
	}
	return &cierrors.APIError{Status: 401, Kind: "auth_failed", Detail: detail, Hint: hint}
}
