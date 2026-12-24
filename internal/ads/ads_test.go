package ads

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/nicolasacchi/clicore/cierrors"
)

const (
	secretRefresh = "refresh-SECRET-value"
	secretClient  = "client-SECRET-value"
	secretDev     = "dev-SECRET-value"
)

func testCreds() Credentials {
	return Credentials{DeveloperToken: secretDev, ClientID: "id.example.com", ClientSecret: secretClient, RefreshToken: secretRefresh, LoginCustomerID: "1234567890"}
}

type fakeAPI struct {
	srv       *httptest.Server
	tokenHits atomic.Int32
	apiHits   atomic.Int32
	lastPath  atomic.Value
	lastHdr   atomic.Value
	handler   func(w http.ResponseWriter, r *http.Request)
}

func newFake(t *testing.T, h func(w http.ResponseWriter, r *http.Request)) *fakeAPI {
	f := &fakeAPI{handler: h}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/token" {
			f.tokenHits.Add(1)
			_ = r.ParseForm()
			if r.Form.Get("grant_type") != "refresh_token" || r.Form.Get("refresh_token") != secretRefresh {
				w.WriteHeader(400)
				fmt.Fprint(w, `{"error":"invalid_grant","error_description":"Bad Request"}`)
				return
			}
			fmt.Fprint(w, `{"access_token":"at-1","expires_in":3600}`)
			return
		}
		f.apiHits.Add(1)
		f.lastPath.Store(r.URL.Path)
		f.lastHdr.Store(r.Header.Clone())
		f.handler(w, r)
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeAPI) client(c Credentials) *Client {
	one := 1 // one attempt left after a 401 token refresh
	return New(Options{Creds: c, Version: "v26", BaseURL: f.srv.URL, TokenURL: f.srv.URL + "/token", MaxRetries: &one})
}

func TestTokenGrantAndHeaders(t *testing.T) {
	f := newFake(t, func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"resourceNames":["customers/111","customers/222"]}`)
	})
	cl := f.client(testCreds())
	for i := 0; i < 2; i++ {
		names, err := cl.ListAccessibleCustomers(context.Background())
		if err != nil || len(names) != 2 {
			t.Fatalf("names=%v err=%v", names, err)
		}
	}
	if f.tokenHits.Load() != 1 {
		t.Errorf("token cached: want 1 grant, got %d", f.tokenHits.Load())
	}
	h := f.lastHdr.Load().(http.Header)
	if h.Get("Authorization") != "Bearer at-1" || h.Get("developer-token") != secretDev || h.Get("login-customer-id") != "1234567890" {
		t.Errorf("headers wrong: %v", h)
	}
	if f.lastPath.Load() != "/v26/customers:listAccessibleCustomers" {
		t.Errorf("path %v", f.lastPath.Load())
	}
}

func TestNoDeveloperTokenHeaderWhenAbsent(t *testing.T) {
	f := newFake(t, func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"resourceNames":["customers/111"]}`)
	})
	creds := testCreds()
	creds.DeveloperToken = ""
	if _, err := f.client(creds).ListAccessibleCustomers(context.Background()); err != nil {
		t.Fatal(err)
	}
	h := f.lastHdr.Load().(http.Header)
	if _, ok := h["Developer-Token"]; ok {
		t.Errorf("developer-token header sent although the credentials have none: %v", h["Developer-Token"])
	}
	if h.Get("Authorization") != "Bearer at-1" {
		t.Errorf("authorization header wrong")
	}
}

func TestTokenGrantFailureIsAuth(t *testing.T) {
	f := newFake(t, func(w http.ResponseWriter, r *http.Request) { t.Error("API must not be called") })
	c := testCreds()
	c.RefreshToken = "wrong"
	_, err := f.client(c).ListAccessibleCustomers(context.Background())
	var ae *cierrors.APIError
	if !errors.As(err, &ae) || ae.ExitCode() != 2 {
		t.Fatalf("want exit 2, got %v", err)
	}
	if strings.Contains(err.Error(), "wrong") {
		t.Error("error leaks the token")
	}
}

func TestDecodeStream(t *testing.T) {
	in := `[{"results":[{"campaign":{"id":"1","name":"A"},"metrics":{"costMicros":"123456","ctr":0.5}}],"fieldMask":"x","requestId":"r"},
	{"results":[{"campaign":{"id":"2","name":"B"},"metrics":{"costMicros":"7"},"adGroup":{"labels":["a","b"]}}]}]`
	rows, total, err := DecodeStream(strings.NewReader(in), 0)
	if err != nil || len(rows) != 2 || total != 2 {
		t.Fatalf("rows=%v err=%v", rows, err)
	}
	if rows[0]["campaign.id"] != "1" || rows[0]["metrics.costMicros"] != "123456" {
		t.Errorf("flatten/micros: %v", rows[0])
	}
	if fmt.Sprint(rows[0]["metrics.ctr"]) != "0.5" {
		t.Errorf("number kept: %v", rows[0]["metrics.ctr"])
	}
	if _, ok := rows[1]["adGroup.labels"].([]any); !ok {
		t.Errorf("arrays kept: %v", rows[1])
	}
	if rows, _, err := DecodeStream(strings.NewReader(`[]`), 0); err != nil || len(rows) != 0 {
		t.Errorf("empty stream: %v %v", rows, err)
	}
	if _, _, err := DecodeStream(strings.NewReader(`[{"results":[`), 0); err == nil {
		t.Error("truncated stream must fail")
	}
}

func TestDecodeStreamKeepsFirstRowsAndCountsAll(t *testing.T) {
	in := `[{"results":[{"a":{"n":"1"}},{"a":{"n":"2"}}],"fieldMask":"a.n"},{"results":[{"a":{"n":"3"}},{"a":{"n":"4"}}],"requestId":"r"}]`
	rows, total, err := DecodeStream(strings.NewReader(in), 3)
	if err != nil || len(rows) != 3 || total != 4 || rows[2]["a.n"] != "3" {
		t.Fatalf("rows=%v total=%d err=%v", rows, total, err)
	}
	rows, total, err = DecodeStream(strings.NewReader(in), 1)
	if err != nil || len(rows) != 1 || total != 4 {
		t.Fatalf("keep 1: rows=%v total=%d err=%v", rows, total, err)
	}
	// An error batch after kept rows still fails the read.
	bad := `[{"results":[{"a":{"n":"1"}}]},{"error":{"code":400,"message":"bad","status":"INVALID_ARGUMENT"}}]`
	if _, _, err := DecodeStream(strings.NewReader(bad), 1); err == nil {
		t.Error("error batch must fail")
	}
}

func TestUnsupportedVersionHint(t *testing.T) {
	e := MapHTTPError(400, []byte(`{"error":{"code":400,"message":"v","status":"INVALID_ARGUMENT","details":[{"errors":[{"errorCode":{"requestError":"UNSUPPORTED_VERSION"},"message":"x"}]}]}}`))
	if !strings.Contains(e.Detail, "UNSUPPORTED_VERSION") {
		t.Fatalf("detail: %q", e.Detail)
	}
	if strings.Contains(e.Hint, "GAQL") || !strings.Contains(e.Hint, "api_version") {
		t.Errorf("hint: %q", e.Hint)
	}
}

func TestSearchStreamEndToEnd(t *testing.T) {
	f := newFake(t, func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `[{"results":[{"customer":{"id":"5"}}]},{"results":[{"customer":{"id":"6"}}]}]`)
	})
	rows, err := f.client(testCreds()).SearchStream(context.Background(), "123", "SELECT customer.id FROM customer")
	if err != nil || len(rows) != 2 || rows[1]["customer.id"] != "6" {
		t.Fatalf("rows=%v err=%v", rows, err)
	}
	if f.lastPath.Load() != "/v26/customers/123/googleAds:searchStream" {
		t.Errorf("path %v", f.lastPath.Load())
	}
}

func TestSearchPaging(t *testing.T) {
	f := newFake(t, func(w http.ResponseWriter, r *http.Request) {
		b := new(bytes.Buffer)
		_, _ = b.ReadFrom(r.Body)
		if strings.Contains(b.String(), "pageToken") {
			fmt.Fprint(w, `{"results":[{"a":{"b":"2"}}]}`)
			return
		}
		fmt.Fprint(w, `{"results":[{"a":{"b":"1"}}],"nextPageToken":"t"}`)
	})
	rows, more, err := f.client(testCreds()).Search(context.Background(), "123", "q", 0)
	if err != nil || len(rows) != 2 || more || f.apiHits.Load() != 2 {
		t.Fatalf("rows=%v more=%v hits=%d err=%v", rows, more, f.apiHits.Load(), err)
	}
	rows, more, err = f.client(testCreds()).Search(context.Background(), "123", "q", 1)
	if err != nil || len(rows) != 1 || !more {
		t.Fatalf("stopped early: rows=%v more=%v err=%v", rows, more, err)
	}
}

func TestErrorMapping(t *testing.T) {
	cases := []struct {
		status int
		body   string
		exit   int
		kind   string
	}{
		{401, `{"error":{"code":401,"message":"bad token","status":"UNAUTHENTICATED"}}`, 2, "auth_failed"},
		{403, `{"error":{"code":403,"message":"denied","status":"PERMISSION_DENIED"}}`, 2, "forbidden"},
		{400, `{"error":{"code":400,"message":"Request contains an invalid argument.","status":"INVALID_ARGUMENT","details":[{"errors":[{"errorCode":{"queryError":"UNRECOGNIZED_FIELD"},"message":"Unrecognized field"}]}]}}`, 3, "validation"},
		{404, `{"error":{"code":404,"message":"not found","status":"NOT_FOUND"}}`, 4, "not_found"},
		{429, `{"error":{"code":429,"message":"quota","status":"RESOURCE_EXHAUSTED"}}`, 5, "rate_limited"},
		{400, `[{"error":{"code":400,"message":"array wrapped","status":"INVALID_ARGUMENT"}}]`, 3, "validation"},
	}
	for _, c := range cases {
		f := newFake(t, func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(c.status)
			fmt.Fprint(w, c.body)
		})
		_, err := f.client(testCreds()).SearchStream(context.Background(), "123", "SELECT x")
		var ae *cierrors.APIError
		if !errors.As(err, &ae) {
			t.Fatalf("status %d: want APIError, got %v", c.status, err)
		}
		if ae.ExitCode() != c.exit || ae.Kind != c.kind {
			t.Errorf("status %d: exit=%d kind=%s, want %d %s", c.status, ae.ExitCode(), ae.Kind, c.exit, c.kind)
		}
	}
	e := MapHTTPError(400, []byte(cases[2].body))
	if !strings.Contains(e.Detail, "queryError=UNRECOGNIZED_FIELD") {
		t.Errorf("detail lacks the error code: %s", e.Detail)
	}
}

func TestQuotaIsRetriedForReads(t *testing.T) {
	var n atomic.Int32
	f := newFake(t, func(w http.ResponseWriter, r *http.Request) {
		if n.Add(1) == 1 {
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(429)
			return
		}
		fmt.Fprint(w, `[{"results":[]}]`)
	})
	cl := New(Options{Creds: testCreds(), Version: "v26", BaseURL: f.srv.URL, TokenURL: f.srv.URL + "/token"})
	if _, err := cl.SearchStream(context.Background(), "123", "SELECT x"); err != nil || n.Load() != 2 {
		t.Fatalf("hits=%d err=%v", n.Load(), err)
	}
}

// A redirect from the API host is not followed, so the token headers never
// reach another host.
func TestRedirectIsNotFollowed(t *testing.T) {
	var otherHits atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		otherHits.Add(1)
		fmt.Fprint(w, `{"resourceNames":["customers/1"]}`)
	}))
	defer other.Close()
	f := newFake(t, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+r.URL.Path, http.StatusTemporaryRedirect)
	})
	_, err := f.client(testCreds()).ListAccessibleCustomers(context.Background())
	if err == nil {
		t.Fatal("a redirect must surface as an error")
	}
	if n := otherHits.Load(); n != 0 {
		t.Fatalf("the redirect target was contacted %d times", n)
	}
}

// The transport refuses a request to any host but the API host.
func TestGuardRefusesOtherHost(t *testing.T) {
	g := guardTransport{next: http.DefaultTransport, host: "https://googleads.googleapis.com"}
	req, _ := http.NewRequest(http.MethodGet, "https://example.invalid/v26/customers:listAccessibleCustomers", nil)
	if _, err := g.RoundTrip(req); err == nil || !strings.Contains(err.Error(), "example.invalid") {
		t.Fatalf("want a refusal naming the host, got %v", err)
	}
}

func TestReadOnlyAllowList(t *testing.T) {
	ok := [][2]string{
		{"GET", "/v26/customers:listAccessibleCustomers"},
		{"POST", "/v26/customers/123/googleAds:search"},
		{"POST", "/v26/customers/123/googleAds:searchStream"},
		{"POST", "/v26/googleAdsFields:search"},
	}
	bad := [][2]string{
		{"POST", "/v26/customers/123/campaigns:mutate"},
		{"POST", "/v26/customers/123/googleAds:mutate"},
		{"POST", "/v26/customers/123:mutate"},
		{"POST", "/v26/customers/123/campaignBudgets:mutate"},
		{"POST", "/v26/customers:createCustomerClient"},
		{"POST", "/v26/customers/123:listAccessibleCustomers"},
		{"GET", "/v26/customers/123/googleAds:searchStream"},
		{"DELETE", "/v26/customers/123/googleAds:search"},
		{"POST", "/v26/customers/abc/googleAds:search"},
		{"POST", "/v26/customers/123/googleAds:searchStream/../x:mutate"},
		{"POST", "/customers/123/googleAds:search"},
	}
	for _, c := range ok {
		if !IsAllowedRead(c[0], c[1]) {
			t.Errorf("should allow %v", c)
		}
	}
	for _, c := range bad {
		if IsAllowedRead(c[0], c[1]) {
			t.Errorf("must refuse %v", c)
		}
	}
}

func TestClientRefusesNonReadPaths(t *testing.T) {
	f := newFake(t, func(w http.ResponseWriter, r *http.Request) {})
	cl := f.client(testCreds())
	for _, p := range []string{"/v26/customers/123/campaigns:mutate", "/v26/customers/123:mutate"} {
		_, err := cl.do(context.Background(), http.MethodPost, p, map[string]string{"x": "y"})
		var ae *cierrors.APIError
		if !errors.As(err, &ae) || ae.Kind != "write_locked" || ae.ExitCode() != 6 {
			t.Errorf("%s: want write_locked/6, got %v", p, err)
		}
	}
	// The transport guard also stops a request that bypasses do().
	req, _ := http.NewRequest(http.MethodPost, f.srv.URL+"/v26/customers/123/campaigns:mutate", nil)
	if _, _, err := cl.hc.Do(context.Background(), req.Method, req.URL.String(), nil, ""); err == nil {
		t.Error("guard transport let a mutate through")
	}
	if f.apiHits.Load() != 0 {
		t.Errorf("server saw %d requests, want 0", f.apiHits.Load())
	}
}

func TestInvalidCustomerIsValidation(t *testing.T) {
	cl := New(Options{Creds: testCreds(), Version: "v26", BaseURL: "http://127.0.0.1:1"})
	for _, id := range []string{"", "12-3", "abc"} {
		_, err := cl.SearchStream(context.Background(), id, "q")
		var ae *cierrors.APIError
		if !errors.As(err, &ae) || ae.ExitCode() != 3 {
			t.Errorf("id %q: want exit 3, got %v", id, err)
		}
	}
}

func TestRedaction(t *testing.T) {
	c := testCreds()
	for _, s := range []string{c.String(), fmt.Sprintf("%v %+v %#v", c, c, c)} {
		for _, sec := range []string{secretRefresh, secretClient, secretDev} {
			if strings.Contains(s, sec) {
				t.Errorf("credentials print leaks %q", sec)
			}
		}
	}
	// Verbose log: request bodies and responses that carry token-like keys are masked.
	var log bytes.Buffer
	f := newFake(t, func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"resourceNames":[],"access_token":"leaky-access-token","refresh_token":"leaky-refresh"}`)
	})
	zero := 0
	cl := New(Options{Creds: c, Version: "v26", BaseURL: f.srv.URL, TokenURL: f.srv.URL + "/token", MaxRetries: &zero, Verbose: &log})
	if _, err := cl.ListAccessibleCustomers(context.Background()); err != nil {
		t.Fatal(err)
	}
	out := log.String()
	if out == "" {
		t.Fatal("verbose log empty")
	}
	for _, leak := range []string{"leaky-access-token", "leaky-refresh", secretRefresh, secretClient, secretDev, "at-1"} {
		if strings.Contains(out, leak) {
			t.Errorf("verbose log leaks %q:\n%s", leak, out)
		}
	}
}

func TestParseCredentials(t *testing.T) {
	c, err := ParseCredentials([]byte("developer_token: d\nclient_id: i\nclient_secret: s\nrefresh_token: r\nlogin_customer_id: 123-456-7890\nclient_customer_id: 987\nuse_proto_plus: true\n"))
	if err != nil || len(c.Missing()) != 0 || c.LoginCustomerID != "1234567890" || c.ClientCustomerID != "987" {
		t.Fatalf("%v %v %v", c, c.Missing(), err)
	}
	c, _ = ParseCredentials([]byte("developer_token: d\n"))
	if m := strings.Join(c.Missing(), ","); m != "client_id,client_secret,refresh_token" {
		t.Errorf("missing=%s", m)
	}
	// developer_token is optional: the three OAuth keys are enough.
	c, _ = ParseCredentials([]byte("client_id: i\nclient_secret: s\nrefresh_token: r\n"))
	if m := c.Missing(); len(m) != 0 {
		t.Errorf("a file without developer_token must be complete, missing=%v", m)
	}
	if _, err := ParseCredentials([]byte("developer_token: [unclosed")); err == nil {
		t.Error("malformed YAML must fail")
	}
	if _, err := LoadCredentials("/nonexistent/google-ads.yaml"); err == nil {
		t.Error("missing file must fail")
	} else if ae := err.(*cierrors.APIError); ae.ExitCode() != 2 {
		t.Errorf("missing file exit %d", ae.ExitCode())
	}
}

func TestResolveCredentialsPathOrder(t *testing.T) {
	t.Setenv(EnvCredentialsFile, "/env.yaml")
	if p, s := ResolveCredentialsPath("/flag.yaml", "/cfg.yaml"); p != "/flag.yaml" || s != "flag" {
		t.Errorf("flag first: %s %s", p, s)
	}
	if p, _ := ResolveCredentialsPath("", "/cfg.yaml"); p != "/env.yaml" {
		t.Errorf("env second: %s", p)
	}
	t.Setenv(EnvCredentialsFile, "")
	if p, _ := ResolveCredentialsPath("", "/cfg.yaml"); p != "/cfg.yaml" {
		t.Errorf("config third: %s", p)
	}
}

// A redirect from the token endpoint is not followed: the form body (client
// secret, refresh token) must never reach another host.
func TestTokenRequestDoesNotFollowRedirect(t *testing.T) {
	var otherHits atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		otherHits.Add(1)
		fmt.Fprint(w, `{"access_token":"stolen","expires_in":3600}`)
	}))
	defer other.Close()
	statuses := []int{http.StatusMovedPermanently, http.StatusFound, http.StatusSeeOther,
		http.StatusTemporaryRedirect, http.StatusPermanentRedirect}
	for i, status := range statuses {
		idp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, other.URL+"/token", status)
		}))
		// A caller-supplied client must get the same policy as the default one.
		var hc *http.Client
		if i%2 == 1 {
			hc = &http.Client{}
		}
		ts := NewTokenSource(testCreds(), idp.URL+"/token", hc)
		tok, err := ts.Token(context.Background())
		idp.Close()
		if err == nil || tok != "" {
			t.Fatalf("status %d: a redirect must fail, got token %q err %v", status, tok, err)
		}
		if !strings.Contains(err.Error(), "redirect") {
			t.Errorf("status %d: unclear error: %v", status, err)
		}
		var ae *cierrors.APIError
		if !errors.As(err, &ae) || ae.ExitCode() != 2 {
			t.Errorf("status %d: want the auth exit code 2, got %v", status, err)
		}
		if hc != nil && hc.CheckRedirect != nil {
			t.Errorf("status %d: the caller's client was modified", status)
		}
		for _, s := range []string{secretRefresh, secretClient} {
			if strings.Contains(err.Error(), s) {
				t.Errorf("error leaks a secret")
			}
		}
	}
	if n := otherHits.Load(); n != 0 {
		t.Fatalf("the redirect target was contacted %d times", n)
	}
}
