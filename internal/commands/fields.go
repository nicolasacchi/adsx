package commands

import (
	"fmt"
	"strings"

	"github.com/nicolasacchi/adsx/internal/ads"
	"github.com/spf13/cobra"
)

var (
	flagFieldCategory   string
	flagFieldSelectable bool
	flagFieldWithRels   bool
)

var fieldsCmd = &cobra.Command{
	Use:   "fields <resource>",
	Short: "List field metadata for a resource, to help write GAQL",
	Long: `Lists the fields of a resource (campaign, ad_group, metrics, segments, ...) or
of any field-name prefix (campaign.bidding), with category, data type and
whether each field is selectable, filterable and sortable.

--selectable-with adds the list of resources each field can be selected with.`,
	Example: `  adsx fields campaign
  adsx fields metrics --jq 'rows.#.name'
  adsx fields ad_group --category ATTRIBUTE`,
	Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		prefix := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(args[0])), ".")
		if !ads.ValidFieldPrefix(prefix) {
			return ads.ValidationErr(fmt.Sprintf("invalid resource %q", args[0]), "use a resource or field prefix such as campaign, metrics or ad_group.status")
		}
		cols := "name, category, data_type, selectable, filterable, sortable, is_repeated"
		if flagFieldWithRels {
			cols += ", selectable_with"
		}
		where := fmt.Sprintf("name LIKE '%s.%%'", prefix)
		if strings.Contains(prefix, ".") {
			where = fmt.Sprintf("name LIKE '%s%%'", prefix)
		}
		if c := strings.ToUpper(flagFieldCategory); c != "" {
			if !ads.ValidFieldPrefix(c) {
				return ads.ValidationErr(fmt.Sprintf("invalid category %q", flagFieldCategory), "RESOURCE, ATTRIBUTE, SEGMENT or METRIC")
			}
			where += fmt.Sprintf(" AND category = '%s'", c)
		}
		if flagFieldSelectable {
			where += " AND selectable = true"
		}
		cl, _, err := newClient()
		if err != nil {
			return err
		}
		rows, err := cl.SearchFields(cmd.Context(), fmt.Sprintf("SELECT %s WHERE %s", cols, where))
		if err != nil {
			return err
		}
		return emitRows(cmd, rows)
	},
}

func init() {
	f := fieldsCmd.Flags()
	f.StringVar(&flagFieldCategory, "category", "", "only RESOURCE, ATTRIBUTE, SEGMENT or METRIC fields")
	f.BoolVar(&flagFieldSelectable, "selectable", false, "only selectable fields")
	f.BoolVar(&flagFieldWithRels, "selectable-with", false, "include the selectable_with list")
	rootCmd.AddCommand(fieldsCmd)
}
