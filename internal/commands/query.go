package commands

import (
	"strings"

	"github.com/nicolasacchi/adsx/internal/ads"
	"github.com/spf13/cobra"
)

var flagPaged bool

var queryCmd = &cobra.Command{
	Use:   "query <GAQL>",
	Short: "Run a GAQL query (searchStream)",
	Long: `Runs a Google Ads Query Language query and prints the rows with nested objects
flattened to dotted keys ("campaign.name", "metrics.costMicros"). Values are
exactly as the API returns them: 64-bit integers are strings and money stays in
micros.

By default the query goes through googleAds:searchStream. --paged uses
googleAds:search with nextPageToken paging instead.`,
	Example: `  adsx query "SELECT campaign.id, campaign.name, metrics.clicks FROM campaign WHERE segments.date DURING LAST_7_DAYS"
  adsx query "SELECT campaign.name FROM campaign" --jq 'rows.#.campaign\.name'`,
	Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		gaql := strings.TrimSpace(args[0])
		if gaql == "" {
			return ads.ValidationErr("empty query", "")
		}
		cl, creds, err := newClient()
		if err != nil {
			return err
		}
		cust, err := customerID(creds.ClientCustomerID)
		if err != nil {
			return err
		}
		var rows []map[string]any
		if flagPaged {
			rows, err = cl.Search(cmd.Context(), cust, gaql, flagLimit)
		} else {
			rows, err = cl.SearchStream(cmd.Context(), cust, gaql)
		}
		if err != nil {
			return err
		}
		return emitRows(cmd, rows)
	},
}

func init() {
	queryCmd.Flags().BoolVar(&flagPaged, "paged", false, "use googleAds:search with paging instead of searchStream")
	rootCmd.AddCommand(queryCmd)
}
