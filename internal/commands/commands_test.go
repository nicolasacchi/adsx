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
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/token") {
			_, _ = fmt.Fprint(w, `{"access_token":"t","expires_in":3600}`)
			return
		}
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
