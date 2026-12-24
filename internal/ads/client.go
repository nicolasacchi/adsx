package ads

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/nicolasacchi/clicore/cierrors"
	"github.com/nicolasacchi/clicore/httpclient"
	"github.com/nicolasacchi/clicore/redact"
)

// DefaultBaseURL is the Google Ads REST host.
const DefaultBaseURL = "https://googleads.googleapis.com"

// The read allow-list. adsx is read-only by construction: every request path
// must match one of these (method, path) pairs, or it is refused before any
// byte leaves the process. There is deliberately no mutate entry.
var allowed = []struct {
	method string
	re     *regexp.Regexp
}{
	{http.MethodGet, regexp.MustCompile(`^/v[0-9]+/customers:listAccessibleCustomers$`)},
	{http.MethodPost, regexp.MustCompile(`^/v[0-9]+/customers/[0-9]+/googleAds:(search|searchStream)$`)},
	{http.MethodPost, regexp.MustCompile(`^/v[0-9]+/googleAdsFields:search$`)},
}

// IsAllowedRead reports whether method+path is on the read allow-list.
func IsAllowedRead(method, path string) bool {
	for _, a := range allowed {
		if a.method == method && a.re.MatchString(path) {
			return true
		}
	}
	return false
}

func writeLocked(method, path string) *cierrors.APIError {
	return &cierrors.APIError{
		Kind:   "write_locked",
		Detail: fmt.Sprintf("refused %s %s: adsx is read-only and this path is not on the read allow-list", method, path),
	}
}

// guardTransport is the single chokepoint: it refuses any request that is not
// on the allow-list, whatever code built it, and any request to a host other
// than the API host, so the bearer token and the developer token cannot be
// sent elsewhere.
type guardTransport struct {
	next http.RoundTripper
	host string // scheme://host[:port] of the API base URL
}

func (g guardTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Scheme+"://"+r.URL.Host != g.host {
		return nil, &cierrors.APIError{
			Kind:   "write_locked",
			Detail: fmt.Sprintf("refused %s to host %s: adsx only talks to %s", r.Method, r.URL.Host, g.host),
		}
	}
	if r.URL.RawQuery != "" || !IsAllowedRead(r.Method, r.URL.Path) {
		return nil, writeLocked(r.Method, r.URL.Path)
	}
	return g.next.RoundTrip(r)
}

// noRedirect makes a 3xx answer the final response: the credentials headers
// are never replayed to a redirect target.
func noRedirect(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

// Options configures a Client.
type Options struct {
	Creds     Credentials
	Version   string // e.g. "v26"
	BaseURL   string // default DefaultBaseURL
	TokenURL  string // default DefaultTokenURL
	HTTP      *http.Client
	UserAgent string
	Verbose   io.Writer // request/response log (redacted); nil = silent
	// MaxRetries overrides the default retry count (tests use 0).
	MaxRetries *int
}

// Client is the read-only Google Ads client.
type Client struct {
	hc      *httpclient.Client
	version string
	base    string
	creds   Credentials
	ts      *TokenSource
	ua      string
	verbose io.Writer
}

type authorizer struct{ c *Client }

func (a authorizer) Apply(ctx context.Context, req *http.Request, _ int) error {
	tok, err := a.c.ts.Token(ctx)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	if a.c.creds.DeveloperToken != "" {
		req.Header.Set("developer-token", a.c.creds.DeveloperToken)
	}
	if a.c.creds.LoginCustomerID != "" {
		req.Header.Set("login-customer-id", a.c.creds.LoginCustomerID)
	}
	if a.c.ua != "" {
		req.Header.Set("User-Agent", a.c.ua)
	}
	return nil
}

func (a authorizer) OnUnauthorized() bool { a.c.ts.Invalidate(); return true }

// New builds a Client.
func New(o Options) *Client {
	c := &Client{version: o.Version, base: strings.TrimRight(o.BaseURL, "/"), creds: o.Creds, ua: o.UserAgent, verbose: o.Verbose}
	if c.base == "" {
		c.base = DefaultBaseURL
	}
	base := http.DefaultTransport
	hc := o.HTTP
	if hc == nil {
		hc = &http.Client{Timeout: 120 * time.Second}
	} else if hc.Transport != nil {
		base = hc.Transport
	}
	host := c.base
	if u, err := url.Parse(c.base); err == nil {
		host = u.Scheme + "://" + u.Host
	}
	guarded := &http.Client{Timeout: hc.Timeout, Transport: guardTransport{next: base, host: host}, CheckRedirect: noRedirect}
	c.ts = NewTokenSource(o.Creds, o.TokenURL, nil)
	opts := []httpclient.Option{
		httpclient.WithHTTPClient(guarded),
		httpclient.WithReadOnlyPOST(func(string) bool { return true }), // every allow-listed POST is a query
	}
	if o.MaxRetries != nil {
		opts = append(opts, httpclient.WithMaxRetries(*o.MaxRetries))
	}
	c.hc = httpclient.New(c.base, authorizer{c}, opts...)
	return c
}

// Version returns the API version segment in use.
func (c *Client) Version() string { return c.version }

func (c *Client) logf(format string, args ...any) {
	if c.verbose != nil {
		_, _ = fmt.Fprintf(c.verbose, format+"\n", args...)
	}
}

// do sends one allow-listed request and returns the body of a 2xx response.
func (c *Client) do(ctx context.Context, method, path string, body any) ([]byte, error) {
	if !IsAllowedRead(method, path) {
		return nil, writeLocked(method, path)
	}
	var payload []byte
	if body != nil {
		var err error
		if payload, err = json.Marshal(body); err != nil {
			return nil, err
		}
	}
	full := c.base + path
	c.logf("> %s %s %s", method, redact.URL(full), redact.Body(payload))
	b, resp, err := c.hc.Do(ctx, method, full, payload, "application/json")
	if err != nil {
		if resp != nil && resp.StatusCode != 0 {
			return nil, &cierrors.APIError{Status: resp.StatusCode, Kind: cierrors.KindForStatus(resp.StatusCode), Detail: err.Error()}
		}
		return nil, unwrapURLError(err)
	}
	if resp == nil {
		// The shared retry loop spent its last attempt on the 401 refresh.
		return nil, MapHTTPError(http.StatusUnauthorized, nil)
	}
	c.logf("< %d %s", resp.StatusCode, redact.Body(truncate(b, 2000)))
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, MapHTTPError(resp.StatusCode, b)
	}
	return b, nil
}

// unwrapURLError surfaces an APIError returned by the transport guard or the
// token source through net/http's *url.Error wrapper.
func unwrapURLError(err error) error {
	var ue *url.Error
	for {
		if e, ok := err.(*cierrors.APIError); ok {
			return e
		}
		if errorsAs(err, &ue) {
			err = ue.Err
			continue
		}
		return err
	}
}

func truncate(b []byte, n int) []byte {
	if len(b) > n {
		return b[:n]
	}
	return b
}

func (c *Client) path(format string, args ...any) string {
	return "/" + c.version + fmt.Sprintf(format, args...)
}

// ListAccessibleCustomers returns the resource names ("customers/123") the
// credentials can reach.
func (c *Client) ListAccessibleCustomers(ctx context.Context) ([]string, error) {
	b, err := c.do(ctx, http.MethodGet, c.path("/customers:listAccessibleCustomers"), nil)
	if err != nil {
		return nil, err
	}
	var out struct {
		ResourceNames []string `json:"resourceNames"`
	}
	if err := json.Unmarshal(b, &out); err != nil {
		return nil, fmt.Errorf("decode listAccessibleCustomers: %w", err)
	}
	return out.ResourceNames, nil
}

// SearchStream runs a GAQL query through googleAds:searchStream and returns the
// flattened rows.
func (c *Client) SearchStream(ctx context.Context, customerID, gaql string) ([]map[string]any, error) {
	rows, _, err := c.SearchStreamN(ctx, customerID, gaql, 0)
	return rows, err
}

// SearchStreamN is SearchStream that keeps only the first keep rows (keep <= 0
// keeps all) and also returns the total row count of the stream.
func (c *Client) SearchStreamN(ctx context.Context, customerID, gaql string, keep int) ([]map[string]any, int, error) {
	if err := checkCustomer(customerID); err != nil {
		return nil, 0, err
	}
	b, err := c.do(ctx, http.MethodPost, c.path("/customers/%s/googleAds:searchStream", customerID), map[string]string{"query": gaql})
	if err != nil {
		return nil, 0, err
	}
	return DecodeStream(bytes.NewReader(b), keep)
}

// Search runs a GAQL query through googleAds:search, following nextPageToken
// until the rows run out or maxRows (> 0) is reached. more reports that it
// stopped while the API had further pages, so len(rows) is not the total.
func (c *Client) Search(ctx context.Context, customerID, gaql string, maxRows int) (rows []map[string]any, more bool, err error) {
	if err := checkCustomer(customerID); err != nil {
		return nil, false, err
	}
	token := ""
	for {
		// pageSize is not accepted by the REST API any more (the server fixes it).
		req := map[string]any{"query": gaql}
		if token != "" {
			req["pageToken"] = token
		}
		b, err := c.do(ctx, http.MethodPost, c.path("/customers/%s/googleAds:search", customerID), req)
		if err != nil {
			return nil, false, err
		}
		var page struct {
			Results       []map[string]any `json:"results"`
			NextPageToken string           `json:"nextPageToken"`
		}
		if err := decodeNumbers(b, &page); err != nil {
			return nil, false, fmt.Errorf("decode search page: %w", err)
		}
		for _, r := range page.Results {
			rows = append(rows, Flatten(r))
		}
		if page.NextPageToken == "" || (maxRows > 0 && len(rows) >= maxRows) {
			return rows, page.NextPageToken != "", nil
		}
		token = page.NextPageToken
	}
}

// SearchFields queries googleAdsFields:search (field metadata) over all pages.
func (c *Client) SearchFields(ctx context.Context, query string) ([]map[string]any, error) {
	var rows []map[string]any
	token := ""
	for {
		req := map[string]any{"query": query}
		if token != "" {
			req["pageToken"] = token
		}
		b, err := c.do(ctx, http.MethodPost, c.path("/googleAdsFields:search"), req)
		if err != nil {
			return nil, err
		}
		var page struct {
			Results       []map[string]any `json:"results"`
			NextPageToken string           `json:"nextPageToken"`
		}
		if err := decodeNumbers(b, &page); err != nil {
			return nil, fmt.Errorf("decode fields page: %w", err)
		}
		for _, r := range page.Results {
			rows = append(rows, Flatten(r))
		}
		if page.NextPageToken == "" {
			return rows, nil
		}
		token = page.NextPageToken
	}
}

func checkCustomer(id string) error {
	if id == "" {
		return validationErr("no customer id", "pass --customer, set ADSX_CUSTOMER_ID or 'adsx config set customer_id <id>'")
	}
	for _, r := range id {
		if r < '0' || r > '9' {
			return validationErr(fmt.Sprintf("invalid customer id %q", id), "digits only, no dashes")
		}
	}
	return nil
}

func decodeNumbers(b []byte, v any) error {
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	return d.Decode(v)
}
