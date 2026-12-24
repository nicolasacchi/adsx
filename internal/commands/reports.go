package commands

import (
	"fmt"
	"time"

	"github.com/nicolasacchi/adsx/internal/output"
	"github.com/nicolasacchi/adsx/internal/reports"
	"github.com/spf13/cobra"
)

var (
	flagFrom, flagTo    string
	flagShowQuery       bool
	flagTotals          bool
	flagByConvDate      bool
	flagActive          bool
	flagAdStatus        string
	flagIncludeEligible bool
)

// now is replaceable in tests.
var now = func() time.Time { return time.Now().UTC() }

// runReport prints the query with --show-query, otherwise runs it through
// searchStream and applies post to the rows.
func runReport(cmd *cobra.Command, gaql string, post func([]map[string]any) []map[string]any) error {
	return runReportLimited(cmd, gaql, post, 0)
}

// runReportLimited is runReport for queries with a server-side GAQL LIMIT: a
// result of exactly serverLimit rows (> 0) is flagged as truncated, with the
// number of rows read as the least the total can be.
func runReportLimited(cmd *cobra.Command, gaql string, post func([]map[string]any) []map[string]any, serverLimit int) error {
	if flagShowQuery {
		_, err := fmt.Fprintln(cmd.OutOrStdout(), gaql)
		return err
	}
	cl, creds, err := newClient()
	if err != nil {
		return err
	}
	cust, err := customerID(creds.ClientCustomerID)
	if err != nil {
		return err
	}
	keep := 0
	if post == nil {
		keep = output.KeepLimit(flagLimit)
	}
	rows, total, err := cl.SearchStreamN(cmd.Context(), cust, gaql, keep)
	if err != nil {
		return err
	}
	rows = reports.Clean(rows)
	if post != nil {
		rows = post(rows)
	}
	more := serverLimit > 0 && total >= serverLimit
	if more && serverLimit == reports.ChangeMaxLimit {
		_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "note: the API returned its maximum of %d rows; the list may be partial, narrow --from/--to\n", serverLimit)
	}
	if post == nil {
		return emitStreamRows(cmd, rows, total, more)
	}
	return emitOpenRows(cmd, rows, more)
}

func addWindowFlags(c *cobra.Command) {
	c.Flags().StringVar(&flagFrom, "from", "", "first day, YYYY-MM-DD (default: 7 days ago; changes: 6 days ago)")
	c.Flags().StringVar(&flagTo, "to", "", "last day, YYYY-MM-DD (default: yesterday; changes: today)")
}

func addShowQuery(c *cobra.Command) {
	c.Flags().BoolVar(&flagShowQuery, "show-query", false, "print the GAQL and exit without calling the API")
}

var campaignsCmd = &cobra.Command{
	Use:   "campaigns",
	Short: "Campaign performance per day: impressions, clicks, cost, conversions, value",
	Long: `One row per campaign per day over --from/--to (default: the last 7 full days):
impressions, clicks, cost (micros), conversions, conversion value, channel type
and status. --totals returns one row per campaign over the window instead.`,
	Example: `  adsx campaigns
  adsx campaigns --from 2026-12-01 --to 2026-12-15 --totals --limit 0`,
	Args: cobra.NoArgs,
	RunE: func(cmd *cobra.Command, _ []string) error {
		w, err := reports.ResolveWindow(flagFrom, flagTo, now())
		if err != nil {
			return err
		}
		return runReport(cmd, reports.CampaignsQuery(w, flagTotals, flagActive), nil)
	},
}

var disapprovedCmd = &cobra.Command{
	Use:   "disapproved",
	Short: "Ads and Shopping products that are not approved",
}

var disapprovedAdsCmd = &cobra.Command{
	Use:   "ads",
	Short: "Ads whose policy summary is not APPROVED, with the policy topics",
	Args:  cobra.NoArgs,
	Example: `  adsx disapproved ads
  adsx disapproved ads --jq 'rows.#.adGroupAd\.policySummary\.approvalStatus'`,
	RunE: func(cmd *cobra.Command, _ []string) error {
		q, err := reports.DisapprovedAdsQuery(flagAdStatus)
		if err != nil {
			return err
		}
		return runReport(cmd, q, nil)
	},
}

var disapprovedProductsCmd = &cobra.Command{
	Use:   "products",
	Short: "Shopping products that are not eligible, with their issues",
	Long: `Reads the shopping_product resource. Its issues field cannot be filtered in
GAQL, so by default the query keeps products whose status is not ELIGIBLE.
--include-eligible reads every product and also keeps eligible ones that carry
issues (slow on a large catalogue).`,
	Args: cobra.NoArgs,
	RunE: func(cmd *cobra.Command, _ []string) error {
		var post func([]map[string]any) []map[string]any
		if flagIncludeEligible {
			post = reports.FilterProductsWithIssues
		}
		return runReport(cmd, reports.DisapprovedProductsQuery(flagIncludeEligible), post)
	},
}

var conversionsCmd = &cobra.Command{
	Use:   "conversions",
	Short: "Conversion actions and conversions by action over a window",
	Long: `Without a subcommand: the conversion actions (name, category, type, status,
primary for goal, counting type, attribution model). "adsx conversions report"
returns conversions and value per action name over --from/--to.`,
	Args: cobra.NoArgs,
	RunE: func(cmd *cobra.Command, _ []string) error {
		return runReport(cmd, reports.ConversionActionsQuery(), nil)
	},
}

var conversionsReportCmd = &cobra.Command{
	Use:   "report",
	Short: "Conversions and conversion value by action over --from/--to",
	Long: `Conversions, conversion value, all conversions and all conversions value per
conversion action over --from/--to.

By default each conversion is counted on the day of the ad interaction (the
click), so a conversion that happens days later falls on the click day. With
--by-conversion-date each conversion is counted on the day it happened, and the
metrics are the *_by_conversion_date variants. The two bases give different
totals for the same window: compare like with like.`,
	Example: `  adsx conversions report --from 2026-12-01 --to 2026-12-07
  adsx conversions report --from 2026-12-01 --to 2026-12-07 --by-conversion-date`,
	Args: cobra.NoArgs,
	RunE: func(cmd *cobra.Command, _ []string) error {
		w, err := reports.ResolveWindow(flagFrom, flagTo, now())
		if err != nil {
			return err
		}
		return runReport(cmd, reports.ConversionsByActionQuery(w, flagByConvDate), nil)
	},
}

var changesCmd = &cobra.Command{
	Use:   "changes",
	Short: "Change history (change_event) over a window, newest first",
	Long: `Reads change_event. The API only keeps the last 30 days (--from may be at most
29 days back) and requires a LIMIT of at most 10000: --limit sets it (default
and maximum 10000; --limit 0 means 10000). --from/--to default to the last 7
days including today. The API can take a minute or more on this resource even
for a small --limit. The query asks for one row more than --limit, so a cut list
is marked as truncated; at the maximum, where no further row can be asked for, a
result of exactly 10000 rows is.`,
	Args: cobra.NoArgs,
	RunE: func(cmd *cobra.Command, _ []string) error {
		lim := flagLimit
		if lim == output.Unlimited {
			lim = 0
		}
		w, lim, err := reports.ChangeWindow(flagFrom, flagTo, now(), lim)
		if err != nil {
			return err
		}
		// One row more than wanted tells whether the list goes on.
		probe := min(lim+1, reports.ChangeMaxLimit)
		return runReportLimited(cmd, reports.ChangesQuery(w, probe), nil, probe)
	},
}

var audiencesCmd = &cobra.Command{
	Use:   "audiences",
	Short: "User lists, Customer Match lists marked",
	Long: `Lists user lists with type, status, sizes, membership life span (days) and the
match rate when the API returns it (only for Customer Match lists). customerMatch
is true for CRM-based lists.`,
	Args: cobra.NoArgs,
	RunE: func(cmd *cobra.Command, _ []string) error {
		return runReport(cmd, reports.AudiencesQuery(), reports.MarkCustomerMatch)
	},
}

func init() {
	addWindowFlags(campaignsCmd)
	campaignsCmd.Flags().BoolVar(&flagTotals, "totals", false, "one row per campaign over the window instead of daily rows")
	campaignsCmd.Flags().BoolVar(&flagActive, "active", false, "leave out REMOVED campaigns")
	disapprovedAdsCmd.Flags().StringVar(&flagAdStatus, "status", "all", "approval status to keep: all, DISAPPROVED, APPROVED_LIMITED, AREA_OF_INTEREST_ONLY, UNKNOWN")
	disapprovedProductsCmd.Flags().BoolVar(&flagIncludeEligible, "include-eligible", false, "also keep eligible products that carry issues (reads every product)")
	addWindowFlags(conversionsReportCmd)
	conversionsReportCmd.Flags().BoolVar(&flagByConvDate, "by-conversion-date", false, "count each conversion on the day it happened instead of the day of the ad interaction")
	addWindowFlags(changesCmd)
	conversionsCmd.AddCommand(conversionsReportCmd)
	disapprovedCmd.AddCommand(disapprovedAdsCmd, disapprovedProductsCmd)
	for _, c := range []*cobra.Command{campaignsCmd, disapprovedAdsCmd, disapprovedProductsCmd, conversionsCmd, conversionsReportCmd, changesCmd, audiencesCmd} {
		addShowQuery(c)
	}
	rootCmd.AddCommand(campaignsCmd, disapprovedCmd, conversionsCmd, changesCmd, audiencesCmd)
}
