// Package commands implements the adsx command tree. Each group lives in its
// own file and registers itself on rootCmd from init().
package commands

import (
	"context"
	"fmt"
	"os"

	"github.com/nicolasacchi/adsx/internal/ads"
	"github.com/nicolasacchi/adsx/internal/config"
	"github.com/nicolasacchi/adsx/internal/output"
	"github.com/nicolasacchi/clicore/cobrahelp"
	"github.com/spf13/cobra"
)

var (
	version = "dev"

	flagCustomer    string
	flagCredentials string
	flagConfig      string
	flagAPIVersion  string
	flagJQ          string
	flagLimit       int
	flagVerbose     bool

	cfg config.Config
)

var rootCmd = &cobra.Command{
	Use:   "adsx",
	Short: "Google Ads CLI (read-only)",
	Long: `adsx reads Google Ads through the REST API: GAQL queries, field metadata and
the account hierarchy. It is read-only by construction: the client refuses any
request that is not on a read allow-list, so there is no mutate path.

Output is JSON. Use --jq for a gjson path filter. Under Claude Code
(CLAUDECODE=1) row lists are capped at 100 unless --limit is given; --limit 0
returns every row. The cap is applied before --jq. Row keys are dotted
("campaign.name"), so escape the dots in --jq paths: rows.#.campaign\.name.
Monetary values are returned as the API sends them (micros, no conversion);
64-bit integers (clicks, impressions, micros) are strings, doubles
(conversions) are numbers.

Credentials: the standard Google Ads client-library YAML file, located by
--credentials, then GOOGLE_ADS_CONFIGURATION_FILE_PATH, then credentials_file
in ~/.config/adsx/config.toml, then ~/google-ads.yaml. Secrets are never
printed.`,
	SilenceUsage:  true,
	SilenceErrors: true,
	PersistentPreRunE: func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("limit") && flagLimit == 0 {
			flagLimit = output.Unlimited
		}
		c, err := config.Load(configPath())
		if err != nil {
			return err
		}
		cfg = c
		return nil
	},
}

// SetVersion stamps the build version.
func SetVersion(v string) {
	version = v
	rootCmd.Version = v
}

// Execute runs the CLI.
func Execute(ctx context.Context) error { return cobrahelp.ExecuteContext(ctx, rootCmd) }

func init() {
	pf := rootCmd.PersistentFlags()
	pf.StringVar(&flagCustomer, "customer", "", "customer id to query (env ADSX_CUSTOMER_ID; default from config, then the credentials file)")
	pf.StringVar(&flagCredentials, "credentials", "", "google-ads.yaml path (env "+ads.EnvCredentialsFile+")")
	pf.StringVar(&flagConfig, "config", "", "config file path (env ADSX_CONFIG; default ~/.config/adsx/config.toml)")
	pf.StringVar(&flagAPIVersion, "api-version", "", "Google Ads API version, e.g. v26 (env ADSX_API_VERSION; default from config, then "+config.DefaultAPIVersion+")")
	pf.StringVar(&flagJQ, "jq", "", "gjson path filter applied to the JSON output, e.g. 'rows.#.campaign\\.name'")
	pf.IntVar(&flagLimit, "limit", 0, "max rows in list outputs (unset: unbounded, 100 under CLAUDECODE; 0: all rows)")
	pf.BoolVar(&flagVerbose, "verbose", false, "log API calls to stderr (secrets redacted)")
}

func configPath() string {
	if flagConfig != "" {
		return flagConfig
	}
	return config.Path()
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

func apiVersion() (string, error) {
	v := firstNonEmpty(flagAPIVersion, os.Getenv("ADSX_API_VERSION"), cfg.APIVersion, config.DefaultAPIVersion)
	if !config.ValidVersion(v) {
		return "", ads.ValidationErr(fmt.Sprintf("invalid api version %q", v), "use the form v26")
	}
	return v, nil
}

// customerID resolves the customer: flag, env, config, then the credentials
// file's client_customer_id (passed by the caller, may be empty).
func customerID(fromCreds string) (string, error) {
	raw := firstNonEmpty(flagCustomer, os.Getenv("ADSX_CUSTOMER_ID"), cfg.CustomerID)
	if raw == "" {
		return fromCreds, nil
	}
	id := config.NormalizeCustomerID(raw)
	if id == "" {
		return "", ads.ValidationErr(fmt.Sprintf("invalid customer id %q", raw), "digits only (dashes are stripped)")
	}
	return id, nil
}

func loadCreds() (ads.Credentials, string, error) {
	path, source := ads.ResolveCredentialsPath(flagCredentials, cfg.CredentialsFile)
	if path == "" {
		_, err := ads.LoadCredentials("")
		return ads.Credentials{}, "", err
	}
	c, err := ads.LoadCredentials(path)
	return c, source, err
}

// testBaseURL and testTokenURL are set only by tests, to point the client at a
// fake server. There is deliberately no flag or env var for them.
var testBaseURL, testTokenURL string

// newClient builds the API client and returns the resolved default customer.
func newClient() (*ads.Client, ads.Credentials, error) {
	creds, _, err := loadCreds()
	if err != nil {
		return nil, creds, err
	}
	v, err := apiVersion()
	if err != nil {
		return nil, creds, err
	}
	o := ads.Options{Creds: creds, Version: v, UserAgent: "adsx/" + version, BaseURL: testBaseURL, TokenURL: testTokenURL}
	if flagVerbose {
		o.Verbose = os.Stderr
	}
	return ads.New(o), creds, nil
}

func emit(cmd *cobra.Command, v any) error {
	return output.Emit(cmd.OutOrStdout(), v, flagJQ)
}

// rowsResult is the shape of every row-list output.
type rowsResult struct {
	Rows      []map[string]any   `json:"rows"`
	Count     int                `json:"count"`
	Truncated *output.Truncation `json:"truncated,omitempty"`
}

func emitRows(cmd *cobra.Command, rows []map[string]any) error {
	return emitOpenRows(cmd, rows, false)
}

// emitOpenRows is emitRows for a read that may have stopped before the end
// (more): len(rows) is then only the least the total can be.
func emitOpenRows(cmd *cobra.Command, rows []map[string]any, more bool) error {
	if rows == nil {
		rows = []map[string]any{}
	}
	capped, tr := output.Cap(rows, flagLimit)
	if more {
		tr = output.MarkOpen(len(capped), len(rows))
	}
	return emit(cmd, rowsResult{Rows: capped, Count: len(capped), Truncated: tr})
}

// emitStreamRows prints rows already trimmed to output.KeepLimit by the
// stream decoder; total is the full row count of the stream. more says that
// the stream itself was cut by a LIMIT, so total is not the full count.
func emitStreamRows(cmd *cobra.Command, rows []map[string]any, total int, more bool) error {
	if rows == nil {
		rows = []map[string]any{}
	}
	tr := output.MarkTruncated(len(rows), total)
	if more {
		tr = output.MarkOpen(len(rows), total)
	}
	return emit(cmd, rowsResult{Rows: rows, Count: len(rows), Truncated: tr})
}
