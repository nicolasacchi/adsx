package reports

import (
	"strings"
	"testing"
	"time"
)

var fixedNow = time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)

func TestResolveWindow(t *testing.T) {
	w, err := ResolveWindow("", "", fixedNow)
	if err != nil || w.From != "2026-12-12" || w.To != "2026-12-18" {
		t.Fatalf("default window: %+v %v", w, err)
	}
	w, err = ResolveWindow("2026-01-01", "2026-01-31", fixedNow)
	if err != nil || w.From != "2026-01-01" || w.To != "2026-01-31" {
		t.Fatalf("explicit window: %+v %v", w, err)
	}
	for _, c := range [][2]string{{"2026-1-1", ""}, {"", "x"}, {"2026-02-01", "2026-01-01"}} {
		if _, err := ResolveWindow(c[0], c[1], fixedNow); err == nil {
			t.Errorf("window %v must fail", c)
		}
	}
}

func TestCampaignsQuery(t *testing.T) {
	w := Window{From: "2026-12-01", To: "2026-12-07"}
	daily := CampaignsQuery(w, false, false)
	for _, want := range []string{"segments.date,", "metrics.cost_micros", "metrics.conversions_value", "campaign.advertising_channel_type", "BETWEEN '2026-12-01' AND '2026-12-07'"} {
		if !strings.Contains(daily, want) {
			t.Errorf("daily query lacks %q: %s", want, daily)
		}
	}
	totals := CampaignsQuery(w, true, false)
	if strings.Contains(strings.Split(totals, " FROM ")[0], "segments.date") {
		t.Errorf("totals must not select segments.date: %s", totals)
	}
}

func TestDisapprovedQueries(t *testing.T) {
	if q, _ := DisapprovedAdsQuery(""); !strings.Contains(q, "approval_status != 'APPROVED'") || !strings.Contains(q, "policy_topic_entries") {
		t.Errorf("ads query: %s", q)
	}
	if q := DisapprovedProductsQuery(false); !strings.Contains(q, "status != 'ELIGIBLE'") {
		t.Errorf("products query: %s", q)
	}
	if q := DisapprovedProductsQuery(true); strings.Contains(q, "WHERE") {
		t.Errorf("include-eligible must not filter: %s", q)
	}
}

func TestFilterProductsWithIssues(t *testing.T) {
	rows := []map[string]any{
		{"shoppingProduct.itemId": "a", "shoppingProduct.status": "ELIGIBLE"},
		{"shoppingProduct.itemId": "b", "shoppingProduct.status": "ELIGIBLE", "shoppingProduct.issues": []any{map[string]any{"type": "X"}}},
		{"shoppingProduct.itemId": "c", "shoppingProduct.status": "NOT_ELIGIBLE"},
	}
	got := FilterProductsWithIssues(rows)
	if len(got) != 2 || got[0]["shoppingProduct.itemId"] != "b" || got[1]["shoppingProduct.itemId"] != "c" {
		t.Errorf("filter: %v", got)
	}
}

func TestConversionQueries(t *testing.T) {
	q := ConversionActionsQuery()
	for _, want := range []string{"primary_for_goal", "counting_type", "attribution_model", "status != 'REMOVED'"} {
		if !strings.Contains(q, want) {
			t.Errorf("actions query lacks %q", want)
		}
	}
}

func TestConversionsByActionQuery(t *testing.T) {
	w := Window{From: "2026-12-01", To: "2026-12-02"}
	where := "FROM customer WHERE segments.date BETWEEN '2026-12-01' AND '2026-12-02'"
	for _, tc := range []struct {
		name   string
		by     bool
		suffix string
	}{
		{"interaction date (default)", false, ""},
		{"conversion date", true, "_by_conversion_date"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			want := "SELECT segments.conversion_action_name, segments.conversion_action_category, " +
				"metrics.conversions" + tc.suffix + ", metrics.conversions_value" + tc.suffix + ", " +
				"metrics.all_conversions" + tc.suffix + ", metrics.all_conversions_value" + tc.suffix + " " + where
			if got := ConversionsByActionQuery(w, tc.by); got != want {
				t.Errorf("got  %s\nwant %s", got, want)
			}
		})
	}
}

func TestChangeWindowLimits(t *testing.T) {
	w, lim, err := ChangeWindow("", "", fixedNow, 0)
	if err != nil || w.From != "2026-12-13" || w.To != "2026-12-19" || lim != ChangeMaxLimit {
		t.Fatalf("default: %+v %d %v", w, lim, err)
	}
	if _, lim, _ = ChangeWindow("", "", fixedNow, 50); lim != 50 {
		t.Errorf("limit kept: %d", lim)
	}
	if _, lim, _ = ChangeWindow("", "", fixedNow, 99999); lim != ChangeMaxLimit {
		t.Errorf("limit capped: %d", lim)
	}
	if _, _, err = ChangeWindow("2026-11-20", "", fixedNow, 0); err != nil {
		t.Errorf("29 days back must work: %v", err)
	}
	if _, _, err = ChangeWindow("2026-11-19", "", fixedNow, 0); err == nil {
		t.Error("30 days back must fail")
	}
	q := ChangesQuery(Window{From: "2026-12-01", To: "2026-12-02"}, 7)
	if !strings.HasSuffix(q, "LIMIT 7") || !strings.Contains(q, "<= '2026-12-02 23:59:59'") {
		t.Errorf("changes query: %s", q)
	}
}

func TestAudiences(t *testing.T) {
	if q := AudiencesQuery(); !strings.Contains(q, "membership_life_span") || !strings.Contains(q, "match_rate_percentage") {
		t.Errorf("audiences query: %s", q)
	}
	rows := MarkCustomerMatch([]map[string]any{{"userList.type": "CRM_BASED"}, {"userList.type": "REMARKETING"}})
	if rows[0]["customerMatch"] != true || rows[1]["customerMatch"] != false {
		t.Errorf("marks: %v", rows)
	}
}

func TestClean(t *testing.T) {
	rows := Clean([]map[string]any{{"campaign.id": "1", "campaign.resourceName": "customers/1/campaigns/1"}})
	if _, ok := rows[0]["campaign.resourceName"]; ok || rows[0]["campaign.id"] != "1" {
		t.Errorf("clean: %v", rows)
	}
}

func TestCampaignsActiveAndAdStatus(t *testing.T) {
	w := Window{From: "2026-12-01", To: "2026-12-07"}
	if q := CampaignsQuery(w, true, true); !strings.Contains(q, "campaign.status != 'REMOVED'") {
		t.Errorf("active filter: %s", q)
	}
	if q := CampaignsQuery(w, true, false); strings.Contains(q, "REMOVED") {
		t.Errorf("default keeps removed: %s", q)
	}
	q, err := DisapprovedAdsQuery("disapproved")
	if err != nil || !strings.Contains(q, "approval_status = 'DISAPPROVED'") {
		t.Errorf("status filter: %q %v", q, err)
	}
	if _, err := DisapprovedAdsQuery("x' OR 1"); err == nil {
		t.Error("bad status must fail")
	}
}
