package commands

import (
	"fmt"
	"strings"

	"github.com/nicolasacchi/adsx/internal/ads"
	"github.com/nicolasacchi/adsx/internal/config"
	"github.com/spf13/cobra"
)

type check struct {
	Name   string `json:"name"`
	OK     bool   `json:"ok"`
	Detail string `json:"detail,omitempty"`
}

var doctorCmd = &cobra.Command{
	Use:   "doctor",
	Short: "Check credentials, token grant, API version and customer access",
	Long: `Runs, in order: credentials file found and well-formed (key names only), the
OAuth2 token grant, the API version accepted by the server, and the default
customer reachable. Later checks are skipped once an earlier one fails. Exits 1
when any check fails.`,
	Args: cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		var checks []check
		add := func(name string, ok bool, detail string) {
			checks = append(checks, check{name, ok, detail})
		}
		finish := func() error {
			failed := 0
			for _, c := range checks {
				if !c.OK {
					failed++
				}
			}
			if err := emit(cmd, map[string]any{"ok": failed == 0, "checks": checks}); err != nil {
				return err
			}
			if failed > 0 {
				return fmt.Errorf("doctor: %d check(s) failed", failed)
			}
			return nil
		}

		path, source := ads.ResolveCredentialsPath(flagCredentials, cfg.CredentialsFile)
		if path == "" {
			add("credentials_file", false, "not found: set --credentials, "+ads.EnvCredentialsFile+", credentials_file in the config, or create ~/google-ads.yaml")
			return finish()
		}
		creds, err := ads.LoadCredentials(path)
		if err != nil {
			add("credentials_file", false, "from "+source+": "+err.Error())
			return finish()
		}
		keys := "client_id, client_secret, refresh_token"
		if creds.DeveloperToken != "" {
			keys = "developer_token, " + keys
		}
		if creds.LoginCustomerID != "" {
			keys += ", login_customer_id"
		}
		if creds.ClientCustomerID != "" {
			keys += ", client_customer_id"
		}
		add("credentials_file", true, "from "+source+"; keys present: "+keys)

		v, err := apiVersion()
		if err != nil {
			add("api_version", false, err.Error())
			return finish()
		}
		cl, _, err := newClient()
		if err != nil {
			add("token_grant", false, err.Error())
			return finish()
		}
		if _, err := ads.NewTokenSource(creds, "", nil).Token(cmd.Context()); err != nil {
			add("token_grant", false, err.Error())
			return finish()
		}
		add("token_grant", true, "refresh-token grant accepted")

		names, err := cl.ListAccessibleCustomers(cmd.Context())
		if err != nil {
			add("api_version", false, v+" rejected or access denied: "+err.Error())
			return finish()
		}
		detail := fmt.Sprintf("%s accepted; %d accessible customer(s)", v, len(names))
		if s, ok := ads.Sunset[v]; ok {
			detail += "; sunset " + s
		} else if v != config.DefaultAPIVersion {
			detail += "; sunset date unknown to adsx, see the Google sunset-dates page"
		}
		add("api_version", true, detail)

		cust, err := customerID(creds.ClientCustomerID)
		switch {
		case err != nil:
			add("customer", false, err.Error())
		case cust == "":
			add("customer", false, "no customer id: pass --customer, set customer_id in the config or client_customer_id in the credentials file")
		default:
			rows, err := cl.SearchStream(cmd.Context(), cust, "SELECT customer.id FROM customer LIMIT 1")
			if err != nil {
				add("customer", false, strings.TrimSpace(err.Error()))
			} else {
				add("customer", true, fmt.Sprintf("default customer reachable (%d row)", len(rows)))
			}
		}
		return finish()
	},
}

func init() { rootCmd.AddCommand(doctorCmd) }
