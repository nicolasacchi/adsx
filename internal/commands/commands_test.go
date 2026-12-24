package commands

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/nicolasacchi/adsx/internal/ads"
	"github.com/nicolasacchi/clicore/cierrors"
	"github.com/spf13/pflag"
)

func TestAPIVersionAndCustomerResolution(t *testing.T) {
	t.Setenv("ADSX_API_VERSION", "")
	t.Setenv("ADSX_CUSTOMER_ID", "")
	flagAPIVersion, flagCustomer = "", ""
	cfg.APIVersion, cfg.CustomerID = "", ""
	if v, err := apiVersion(); err != nil || v != "v26" {
		t.Errorf("default version: %q %v", v, err)
	}
	cfg.APIVersion = "v25"
	flagAPIVersion = "v24"
	if v, _ := apiVersion(); v != "v24" {
		t.Errorf("flag wins: %q", v)
	}
	flagAPIVersion = "24"
	if _, err := apiVersion(); err == nil {
		t.Error("bad version must fail")
	}
	flagAPIVersion = ""
	cfg.CustomerID = "111"
	if id, _ := customerID("999"); id != "111" {
		t.Errorf("config beats credentials file: %q", id)
	}
	flagCustomer = "222-333"
	if id, _ := customerID("999"); id != "222333" {
		t.Errorf("flag wins: %q", id)
	}
	flagCustomer = "x"
	if _, err := customerID(""); err == nil {
		t.Error("bad customer must fail")
	}
	flagCustomer, cfg.CustomerID = "", ""
}

func TestNoMutateCommand(t *testing.T) {
	for _, c := range rootCmd.Commands() {
		if strings.Contains(strings.ToLower(c.Name()), "mutate") {
			t.Errorf("command %q must not exist", c.Name())
		}
	}
}

func TestReportCommandsRegisteredAndShowQuery(t *testing.T) {
	t.Setenv("ADSX_CONFIG", filepath.Join(t.TempDir(), "config.toml"))
	for _, name := range []string{"campaigns", "disapproved", "conversions", "changes", "audiences"} {
		found := false
		for _, c := range rootCmd.Commands() {
			found = found || c.Name() == name
		}
		if !found {
			t.Errorf("command %q missing", name)
		}
	}
	var buf strings.Builder
	rootCmd.SetOut(&buf)
	rootCmd.SetArgs([]string{"audiences", "--show-query"})
	defer func() { rootCmd.SetOut(nil); rootCmd.SetArgs(nil); flagShowQuery = false }()
	if err := rootCmd.Execute(); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(buf.String(), "SELECT user_list.id") {
		t.Errorf("show-query output: %q", buf.String())
	}
}

// runCLI runs the cobra tree against a fake API and returns stdout, stderr and
// the error. rowsInStream is the number of rows the fake searchStream returns.
func runCLI(t *testing.T, rowsInStream int, args ...string) (string, string, error) {
	t.Helper()
	return runCLIWith(t, func(w http.ResponseWriter, _ *http.Request) {
		var sb strings.Builder
		sb.WriteString(`[{"results":[`)
		for i := 0; i < rowsInStream; i++ {
			if i > 0 {
				sb.WriteString(",")
			}
			fmt.Fprintf(&sb, `{"campaign":{"id":"%d","name":"c%d"}}`, i, i)
		}
		sb.WriteString(`]}]`)
		_, _ = fmt.Fprint(w, sb.String())
	}, args...)
}

// runCLIWith is runCLI with the given API handler; tokens are always granted.
func runCLIWith(t *testing.T, api http.HandlerFunc, args ...string) (string, string, error) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/token") {
			_, _ = fmt.Fprint(w, `{"access_token":"t","expires_in":3600}`)
			return
		}
		api(w, r)
	}))
	t.Cleanup(srv.Close)
	testBaseURL, testTokenURL = srv.URL, srv.URL+"/token"
	t.Cleanup(func() { testBaseURL, testTokenURL = "", "" })

	dir := t.TempDir()
	creds := filepath.Join(dir, "google-ads.yaml")
	if err := os.WriteFile(creds, []byte("developer_token: d\nclient_id: i\nclient_secret: s\nrefresh_token: r\nclient_customer_id: 1234567890\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(ads.EnvCredentialsFile, creds)
	t.Setenv("ADSX_CONFIG", filepath.Join(dir, "config.toml"))
	t.Setenv("CLAUDECODE", "1")
	var out, errb bytes.Buffer
	rootCmd.SetOut(&out)
	rootCmd.SetErr(&errb)
	rootCmd.SetArgs(args)
	err := rootCmd.Execute()
	for _, f := range []*pflag.Flag{rootCmd.PersistentFlags().Lookup("limit"), rootCmd.PersistentFlags().Lookup("jq")} {
		_ = f.Value.Set(f.DefValue)
		f.Changed = false
	}
	return out.String(), errb.String(), err
}

func TestQueryCapMarkerAndLimitZero(t *testing.T) {
	out, _, err := runCLI(t, 150, "query", "SELECT campaign.id FROM campaign")
	if err != nil {
		t.Fatal(err)
	}
	var res struct {
		Rows      []map[string]any `json:"rows"`
		Count     int              `json:"count"`
		Truncated struct {
			Shown, Total int
		} `json:"truncated"`
	}
	if err := json.Unmarshal([]byte(out), &res); err != nil {
		t.Fatal(err)
	}
	if res.Count != 100 || len(res.Rows) != 100 || res.Truncated.Shown != 100 || res.Truncated.Total != 150 {
		t.Errorf("agent cap: count=%d trunc=%+v", res.Count, res.Truncated)
	}
	out, _, err = runCLI(t, 150, "query", "SELECT campaign.id FROM campaign", "--limit", "0")
	if err != nil || strings.Contains(out, `"truncated"`) || !strings.Contains(out, `"count": 150`) {
		t.Errorf("--limit 0: err=%v out=%.200s", err, out)
	}
	out, _, err = runCLI(t, 5, "query", "SELECT campaign.id FROM campaign", "--limit", "2")
	if err != nil || !strings.Contains(out, `"total": 5`) || !strings.Contains(out, `"shown": 2`) {
		t.Errorf("--limit 2: err=%v out=%.300s", err, out)
	}
}

// serveRows is a fake API with total rows. searchStream applies the LIMIT of
// the query; search pages by pageSize rows.
func serveRows(t *testing.T, total, pageSize int) http.HandlerFunc {
	t.Helper()
	list := func(from, to int) string {
		rows := []string{}
		for i := from; i < to; i++ {
			rows = append(rows, fmt.Sprintf(`{"campaign":{"id":"%d"}}`, i))
		}
		return strings.Join(rows, ",")
	}
	return func(w http.ResponseWriter, r *http.Request) {
		var req struct{ Query, PageToken string }
		_ = json.NewDecoder(r.Body).Decode(&req)
		if strings.HasSuffix(r.URL.Path, ":search") {
			from, _ := strconv.Atoi(req.PageToken)
			to, next := min(from+pageSize, total), ""
			if to < total {
				next = fmt.Sprintf(`,"nextPageToken":"%d"`, to)
			}
			_, _ = fmt.Fprintf(w, `{"results":[%s]%s}`, list(from, to), next)
			return
		}
		n := total
		if _, limit, ok := strings.Cut(req.Query, " LIMIT "); ok {
			l, _ := strconv.Atoi(limit)
			n = min(n, l)
		}
		_, _ = fmt.Fprintf(w, `[{"results":[%s]}]`, list(0, n))
	}
}

func TestCutListsAreMarked(t *testing.T) {
	const page = 20
	paged := func(limit string) []string {
		return []string{"query", "SELECT campaign.id FROM campaign", "--paged", "--limit", limit}
	}
	changes := func(limit string) []string { return []string{"changes", "--limit", limit} }
	for _, tc := range []struct {
		name  string
		total int
		args  []string
		count int
		trunc string // the truncated object, "" when absent
	}{
		{"paged, stops early", 50, paged("5"), 5, `{"truncated":true,"shown":5,"total_at_least":20}`},
		{"paged, limit on a page boundary", 50, paged("20"), 20, `{"truncated":true,"shown":20,"total_at_least":20}`},
		{"paged, last page read", 50, paged("45"), 45, `{"truncated":true,"shown":45,"total":50}`},
		{"paged, everything", 50, paged("0"), 50, ""},
		{"changes, cut", 50, changes("3"), 3, `{"truncated":true,"shown":3,"total_at_least":4}`},
		{"changes, exact", 50, changes("50"), 50, ""},
		{"changes, API maximum", 10500, changes("0"), 10000, `{"truncated":true,"shown":10000,"total_at_least":10000}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Cleanup(func() { flagPaged = false })
			out, notes, err := runCLIWith(t, serveRows(t, tc.total, page), tc.args...)
			if err != nil {
				t.Fatal(err)
			}
			var res struct {
				Rows      []map[string]any `json:"rows"`
				Count     int              `json:"count"`
				Truncated json.RawMessage  `json:"truncated"`
			}
			if err := json.Unmarshal([]byte(out), &res); err != nil {
				t.Fatal(err)
			}
			var trunc bytes.Buffer
			if len(res.Truncated) > 0 {
				_ = json.Compact(&trunc, res.Truncated)
			}
			if res.Count != tc.count || len(res.Rows) != tc.count || trunc.String() != tc.trunc {
				t.Errorf("count %d, rows %d, truncated %s; want %d, %s", res.Count, len(res.Rows), trunc.String(), tc.count, tc.trunc)
			}
			if strings.Contains(notes, "maximum of 10000") != (tc.count == 10000) {
				t.Errorf("stderr = %q", notes)
			}
		})
	}
}

func TestQueryJQAndBadDates(t *testing.T) {
	out, _, err := runCLI(t, 3, "query", "SELECT campaign.name FROM campaign", "--jq", `rows.#.campaign\.name`)
	if err != nil || !strings.Contains(out, `"c0"`) || !strings.Contains(out, `"c2"`) {
		t.Errorf("jq: err=%v out=%q", err, out)
	}
	_, _, err = runCLI(t, 0, "campaigns", "--from", "2026-12-09", "--to", "2026-12-01")
	var ae *cierrors.APIError
	if !errors.As(err, &ae) || ae.Kind != "validation" {
		t.Errorf("--from after --to must be a validation error: %v", err)
	}
}

func TestConversionsReportByConversionDateFlag(t *testing.T) {
	t.Setenv("ADSX_CONFIG", filepath.Join(t.TempDir(), "config.toml"))
	for _, tc := range []struct {
		name string
		args []string
		want string
		not  string
	}{
		{"default", nil, "metrics.conversions, metrics.conversions_value, metrics.all_conversions, metrics.all_conversions_value FROM", "by_conversion_date"},
		{"by conversion date", []string{"--by-conversion-date"}, "metrics.conversions_by_conversion_date, metrics.conversions_value_by_conversion_date, metrics.all_conversions_by_conversion_date, metrics.all_conversions_value_by_conversion_date FROM", "metrics.conversions,"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var buf strings.Builder
			rootCmd.SetOut(&buf)
			rootCmd.SetArgs(append([]string{"conversions", "report", "--from", "2026-12-01", "--to", "2026-12-02", "--show-query"}, tc.args...))
			defer func() {
				rootCmd.SetOut(nil)
				rootCmd.SetArgs(nil)
				flagShowQuery, flagByConvDate, flagFrom, flagTo = false, false, "", ""
			}()
			if err := rootCmd.Execute(); err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(buf.String(), tc.want) || strings.Contains(buf.String(), tc.not) {
				t.Errorf("query: %s", buf.String())
			}
		})
	}
}
