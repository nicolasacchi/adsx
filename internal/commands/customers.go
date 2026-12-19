package commands

import (
	"strings"

	"github.com/nicolasacchi/adsx/internal/ads"
	"github.com/nicolasacchi/adsx/internal/config"
	"github.com/spf13/cobra"
)

var (
	flagTree    bool
	flagManager string
)

var customersCmd = &cobra.Command{Use: "customers", Short: "Accessible customers and account hierarchy"}

const hierarchyGAQL = `SELECT customer_client.id, customer_client.descriptive_name, customer_client.level, customer_client.manager, customer_client.status, customer_client.currency_code, customer_client.time_zone, customer_client.test_account FROM customer_client`

var customersListCmd = &cobra.Command{
	Use:   "list",
	Short: "List the customers the credentials can access",
	Long: `Lists the customer ids returned by customers:listAccessibleCustomers.

--tree also reads the hierarchy under a manager account through the
customer_client resource (the manager is --manager, else login_customer_id from
the credentials file, else the default customer).`,
	Args: cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		cl, creds, err := newClient()
		if err != nil {
			return err
		}
		names, err := cl.ListAccessibleCustomers(cmd.Context())
		if err != nil {
			return err
		}
		ids := make([]string, 0, len(names))
		for _, n := range names {
			ids = append(ids, strings.TrimPrefix(n, "customers/"))
		}
		out := map[string]any{"accessible": ids, "count": len(ids)}
		if flagTree {
			mgr := config.NormalizeCustomerID(flagManager)
			if flagManager != "" && mgr == "" {
				return ads.ValidationErr("invalid --manager", "digits only")
			}
			if mgr == "" {
				mgr = creds.LoginCustomerID
			}
			if mgr == "" {
				if mgr, err = customerID(creds.ClientCustomerID); err != nil {
					return err
				}
			}
			rows, err := cl.SearchStream(cmd.Context(), mgr, hierarchyGAQL)
			if err != nil {
				return err
			}
			out["hierarchy_count"] = len(rows)
			out["hierarchy"] = rows
		}
		return emit(cmd, out)
	},
}

func init() {
	customersListCmd.Flags().BoolVar(&flagTree, "tree", false, "also list the customer_client hierarchy under the manager account")
	customersListCmd.Flags().StringVar(&flagManager, "manager", "", "manager customer id for --tree")
	customersCmd.AddCommand(customersListCmd)
	rootCmd.AddCommand(customersCmd)
}
