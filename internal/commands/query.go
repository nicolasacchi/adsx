package commands

import (
	"strings"

	"github.com/nicolasacchi/adsx/internal/ads"
	"github.com/nicolasacchi/adsx/internal/output"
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
googleAds:search with nextPageToken paging instead.

Only the first --limit rows are kept in memory (the cap marker still reports
the total), but the HTTP response of searchStream is read whole: for a very
large result set add a LIMIT to the GAQL, or use --paged, which stops after the
page that reaches --limit; the marker then gives total_at_least, not the total.`,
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
		if flagPaged {
			rows, more, err := cl.Search(cmd.Context(), cust, gaql, flagLimit)
			if err != nil {
				return err
			}
			return emitOpenRows(cmd, rows, more)
		}
		rows, total, err := cl.SearchStreamN(cmd.Context(), cust, gaql, output.KeepLimit(flagLimit))
		if err != nil {
			return err
		}
		return emitStreamRows(cmd, rows, total, false)
	},
}

func init() {
	queryCmd.Flags().BoolVar(&flagPaged, "paged", false, "use googleAds:search with paging instead of searchStream")
	rootCmd.AddCommand(queryCmd)
}
