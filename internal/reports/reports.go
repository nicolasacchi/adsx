// Package reports holds the GAQL behind each named report and the small
// post-processing each one needs. Every query lives here, in one place, so the
// commands can print it with --show-query and the tests can pin it.
package reports

import (
	"fmt"
	"strings"
	"time"

	"github.com/nicolasacchi/adsx/internal/ads"
)

const dateLayout = "2006-01-02"

// Change-history limits, verified live against the API: change_event rows exist
// for the last 30 days only (a start date 30 or more days back fails with
// START_DATE_TOO_OLD, 29 days back works) and the query must carry a LIMIT of
// at most 10000 (no LIMIT: LIMIT_NOT_SPECIFIED; above 10000: INVALID_LIMIT_CLAUSE).
const (
	ChangeMaxDaysBack = 29
	ChangeMaxLimit    = 10000
)

// Window is an inclusive date range.
type Window struct{ From, To string }

// DefaultWindow is the last 7 full days: today-7 .. yesterday, like the API's
// LAST_7_DAYS preset (today is partial and left out).
func DefaultWindow(now time.Time) Window {
	return Window{From: now.AddDate(0, 0, -7).Format(dateLayout), To: now.AddDate(0, 0, -1).Format(dateLayout)}
}

// ResolveWindow fills the defaults and validates from/to (YYYY-MM-DD).
func ResolveWindow(from, to string, now time.Time) (Window, error) {
	w := DefaultWindow(now)
	if from != "" {
		w.From = from
	}
	if to != "" {
		w.To = to
	}
	f, err := time.Parse(dateLayout, w.From)
	if err != nil {
		return w, ads.ValidationErr(fmt.Sprintf("invalid --from %q", w.From), "use YYYY-MM-DD")
	}
	t, err := time.Parse(dateLayout, w.To)
	if err != nil {
		return w, ads.ValidationErr(fmt.Sprintf("invalid --to %q", w.To), "use YYYY-MM-DD")
	}
	if f.After(t) {
		return w, ads.ValidationErr(fmt.Sprintf("--from %s is after --to %s", w.From, w.To), "")
	}
	return w, nil
}

// CampaignsQuery: per campaign per day, or one row per campaign when totals.
// Without segments.date in SELECT the API aggregates over the date filter.
func CampaignsQuery(w Window, totals, activeOnly bool) string {
	sel := []string{"campaign.id", "campaign.name", "campaign.status", "campaign.advertising_channel_type"}
	if !totals {
		sel = append(sel, "segments.date")
	}
	sel = append(sel, "metrics.impressions", "metrics.clicks", "metrics.cost_micros", "metrics.conversions", "metrics.conversions_value")
	order := "campaign.id"
	if !totals {
		order = "segments.date, campaign.id"
	}
	where := fmt.Sprintf("segments.date BETWEEN '%s' AND '%s'", w.From, w.To)
	if activeOnly {
		where += " AND campaign.status != 'REMOVED'"
	}
	return fmt.Sprintf("SELECT %s FROM campaign WHERE %s ORDER BY %s", strings.Join(sel, ", "), where, order)
}

// AdApprovalStatuses are the values --status accepts for disapproved ads.
var AdApprovalStatuses = []string{"DISAPPROVED", "APPROVED_LIMITED", "AREA_OF_INTEREST_ONLY", "UNKNOWN"}

// DisapprovedAdsQuery lists ads whose policy summary is not APPROVED. status
// narrows it to one approval status; "" or "all" keeps every non-approved one.
func DisapprovedAdsQuery(status string) (string, error) {
	cond := "ad_group_ad.policy_summary.approval_status != 'APPROVED'"
	if status != "" && !strings.EqualFold(status, "all") {
		ok := false
		for _, v := range AdApprovalStatuses {
			if strings.EqualFold(status, v) {
				status, ok = v, true
			}
		}
		if !ok {
			return "", ads.ValidationErr(fmt.Sprintf("invalid --status %q", status), "one of all, "+strings.Join(AdApprovalStatuses, ", "))
		}
		cond = "ad_group_ad.policy_summary.approval_status = '" + status + "'"
	}
	return "SELECT campaign.id, campaign.name, ad_group.id, ad_group.name, ad_group_ad.ad.id, ad_group_ad.ad.type, " +
		"ad_group_ad.status, ad_group_ad.policy_summary.approval_status, ad_group_ad.policy_summary.review_status, " +
		"ad_group_ad.policy_summary.policy_topic_entries " +
		"FROM ad_group_ad WHERE " + cond + " AND ad_group_ad.status != 'REMOVED'", nil
}

// DisapprovedProductsQuery lists Shopping products. shopping_product.issues is
// not filterable, so the filter is on status; includeEligible reads every
// product so ELIGIBLE ones that carry issues (warnings) can be kept client side.
func DisapprovedProductsQuery(includeEligible bool) string {
	q := "SELECT shopping_product.item_id, shopping_product.title, shopping_product.brand, shopping_product.merchant_center_id, " +
		"shopping_product.feed_label, shopping_product.language_code, shopping_product.status, shopping_product.issues " +
		"FROM shopping_product"
	if !includeEligible {
		q += " WHERE shopping_product.status != 'ELIGIBLE'"
	}
	return q
}

// ConversionActionsQuery lists the conversion actions that are not removed.
func ConversionActionsQuery() string {
	return "SELECT conversion_action.id, conversion_action.name, conversion_action.category, conversion_action.type, " +
		"conversion_action.status, conversion_action.primary_for_goal, conversion_action.counting_type, " +
		"conversion_action.attribution_model_settings.attribution_model " +
		"FROM conversion_action WHERE conversion_action.status != 'REMOVED' ORDER BY conversion_action.name"
}

// ConversionsByActionQuery returns conversions per action name over the window.
// By default the four metrics are attributed to the date of the ad interaction;
// byConversionDate selects the *_by_conversion_date variants, which attribute
// each conversion to the day it happened.
func ConversionsByActionQuery(w Window, byConversionDate bool) string {
	suffix := ""
	if byConversionDate {
		suffix = "_by_conversion_date"
	}
	return fmt.Sprintf("SELECT segments.conversion_action_name, segments.conversion_action_category, "+
		"metrics.conversions%[3]s, metrics.conversions_value%[3]s, metrics.all_conversions%[3]s, metrics.all_conversions_value%[3]s "+
		"FROM customer WHERE segments.date BETWEEN '%[1]s' AND '%[2]s'", w.From, w.To, suffix)
}

// ChangeWindow validates a change-history window against the API limits and
// returns the GAQL LIMIT to use. limit <= 0 means the API maximum.
func ChangeWindow(from, to string, now time.Time, limit int) (Window, int, error) {
	w := Window{From: now.AddDate(0, 0, -6).Format(dateLayout), To: now.Format(dateLayout)}
	if from != "" {
		w.From = from
	}
	if to != "" {
		w.To = to
	}
	win, err := ResolveWindow(w.From, w.To, now)
	if err != nil {
		return win, 0, err
	}
	f, _ := time.Parse(dateLayout, win.From)
	oldest := now.AddDate(0, 0, -ChangeMaxDaysBack)
	if f.Before(time.Date(oldest.Year(), oldest.Month(), oldest.Day(), 0, 0, 0, 0, time.UTC)) {
		return win, 0, ads.ValidationErr(fmt.Sprintf("--from %s is too old: change history goes back %d days (earliest %s)",
			win.From, ChangeMaxDaysBack, oldest.Format(dateLayout)), "")
	}
	if limit <= 0 || limit > ChangeMaxLimit {
		limit = ChangeMaxLimit
	}
	return win, limit, nil
}

// ChangesQuery lists change events, newest first. The API requires the LIMIT.
func ChangesQuery(w Window, limit int) string {
	return fmt.Sprintf("SELECT change_event.change_date_time, change_event.user_email, change_event.client_type, "+
		"change_event.change_resource_type, change_event.resource_change_operation, change_event.changed_fields, "+
		"change_event.change_resource_name, change_event.campaign, change_event.ad_group "+
		"FROM change_event WHERE change_event.change_date_time >= '%s' AND change_event.change_date_time <= '%s 23:59:59' "+
		"ORDER BY change_event.change_date_time DESC LIMIT %d", w.From, w.To, limit)
}

// AudiencesQuery lists user lists with the fields that mark Customer Match.
func AudiencesQuery() string {
	return "SELECT user_list.id, user_list.name, user_list.type, user_list.membership_status, user_list.membership_life_span, " +
		"user_list.size_for_search, user_list.size_for_display, user_list.match_rate_percentage, " +
		"user_list.crm_based_user_list.upload_key_type, user_list.crm_based_user_list.data_source_type " +
		"FROM user_list ORDER BY user_list.name"
}

// Clean drops the resourceName keys the API adds to every selected resource.
func Clean(rows []map[string]any) []map[string]any {
	for _, r := range rows {
		for k := range r {
			if strings.HasSuffix(k, ".resourceName") {
				delete(r, k)
			}
		}
	}
	return rows
}

// FilterProductsWithIssues keeps products that are not eligible or carry issues.
func FilterProductsWithIssues(rows []map[string]any) []map[string]any {
	var out []map[string]any
	for _, r := range rows {
		iss, _ := r["shoppingProduct.issues"].([]any)
		if r["shoppingProduct.status"] != "ELIGIBLE" || len(iss) > 0 {
			out = append(out, r)
		}
	}
	return out
}

// MarkCustomerMatch adds customerMatch (bool) to each user list. Customer Match
// lists are the CRM_BASED ones.
func MarkCustomerMatch(rows []map[string]any) []map[string]any {
	for _, r := range rows {
		r["customerMatch"] = r["userList.type"] == "CRM_BASED"
	}
	return rows
}
