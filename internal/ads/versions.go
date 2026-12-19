package ads

// Sunset maps API major versions to their sunset month, from
// https://developers.google.com/google-ads/api/docs/sunset-dates (checked
// 2026-12-19). It only feeds the doctor hint; Google's page is authoritative.
var Sunset = map[string]string{
	"v23": "2027-02",
	"v24": "2027-05",
	"v25": "2027-08",
	"v26": "2027-11",
}
