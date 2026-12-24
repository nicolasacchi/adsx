# adsx

Read-only Google Ads CLI. GAQL queries, field metadata and the account
hierarchy over the Google Ads REST API, as JSON, built on the shared
[clicore](https://github.com/nicolasacchi/clicore) conventions.

adsx is read-only by construction: the client has a read allow-list
(`customers:listAccessibleCustomers`, `googleAds:search`, `googleAds:searchStream`,
`googleAdsFields:search`) and refuses every other path with exit 6, before
anything is sent. There is no mutate call in the code.

adsx is an unofficial tool, not affiliated with, endorsed by or supported by Google.

## Install

Requires Go 1.27 or newer (see `go.mod`).

```sh
git clone https://github.com/nicolasacchi/adsx
cd adsx
make install     # always through make: plain `go install` stamps version "dev"
```

The binary is installed in `$(go env GOPATH)/bin` (or `$GOBIN`): make sure that
directory is on your `PATH`.

Prebuilt Linux and macOS binaries (amd64, arm64) are attached to each release on
the [Releases page](https://github.com/nicolasacchi/adsx/releases).

## Credentials

adsx reads the standard Google Ads client-library YAML file. Required keys:
`client_id`, `client_secret`, `refresh_token`; optional: `developer_token`,
`login_customer_id`, `client_customer_id`. You need an OAuth2 client id and
client secret from a Google Cloud project where the Google Ads API is enabled,
and a refresh token obtained for that client (see
[OAuth 2.0 for the Google Ads API](https://developers.google.com/google-ads/api/docs/oauth/overview)).
API access is granted to that Cloud project: Google sunset
[developer tokens](https://developers.google.com/google-ads/api/docs/api-policy/developer-token)
on 2026-09-09 and the API ignores the header, so adsx sends `developer_token`
only when the file has one.
The file is located by, in order:

1. `--credentials <path>`
2. `GOOGLE_ADS_CONFIGURATION_FILE_PATH`
3. `credentials_file` in `~/.config/adsx/config.toml`
4. `~/google-ads.yaml`

Secrets are never copied, stored or printed (`--verbose` redacts them).

## Usage

```sh
adsx doctor                                   # credentials, token grant, API version, customer
adsx query "SELECT campaign.name, metrics.clicks FROM campaign WHERE segments.date DURING LAST_7_DAYS"
adsx query "SELECT campaign.name FROM campaign" --jq 'rows.#.campaign\.name'
adsx query "..." --paged                      # googleAds:search with paging
adsx fields campaign --selectable             # field metadata to help write GAQL
adsx customers list                           # accessible customers
adsx customers list --tree --manager 1234567890   # + customer_client hierarchy
adsx config show
adsx config set customer_id 123-456-7890      # also: credentials_file, api_version
```

Customer: `--customer`, then `ADSX_CUSTOMER_ID`, then `customer_id` in the config,
then `client_customer_id` in the credentials file.

Output: `{"rows":[...],"count":N}`; nested objects are flattened to dotted keys
(`campaign.name`, `metrics.costMicros`). Values are exactly as the API returns
them: 64-bit integers are strings and money stays in micros. Under
`CLAUDECODE=1` row lists are capped at 100 (a `truncated` marker says so); pass
`--limit N`, or `--limit 0` for all rows. Only the first N rows are kept in
memory and the marker carries the total, but the `searchStream` HTTP response is
read whole (a 1M-row result took about 0.8 GB and 14 s): add a GAQL `LIMIT` or
use `query --paged` for very large reads: it stops after the page that reaches
`--limit`, and the marker then has `total_at_least` instead of `total`.

`--jq` paths address the dotted keys, so escape the dots:
`--jq 'rows.#.campaign\.name'`. Types are as the API sends them: int64 fields
(clicks, impressions, micros) are strings, double fields (conversions) are
numbers.

## Named reports

Each report takes `--customer`, `--limit` and `--jq` like every command, and
`--show-query` prints the GAQL it runs without calling the API. `--from`/`--to`
(YYYY-MM-DD) default to the last 7 full days (`changes` differs, see below).
The defaults use the machine's clock, not the account time zone: pass `--from`
and `--to` when they differ. Money stays in micros.

### campaigns

```
adsx campaigns --from 2026-12-01 --to 2026-12-07
adsx campaigns --totals --limit 0
```

One row per campaign per day: impressions, clicks, costMicros, conversions,
conversionsValue, channel type, status. `--totals` aggregates over the window
and lists every campaign, REMOVED ones included; `--active` leaves them out.
Days with no impressions have no daily row.

### disapproved ads / disapproved products

```
adsx disapproved ads
adsx disapproved products
```

Ads: `ad_group_ad.policy_summary.approval_status != APPROVED`, with the policy
topic entries. Products: the `shopping_product` resource (status and issues).
`issues` is not filterable in GAQL, so the default keeps `status != ELIGIBLE`;
`--include-eligible` reads every product and also keeps eligible ones that carry
issues.

`disapproved ads` lists every non-approved ad by default, which includes
`APPROVED_LIMITED` and `AREA_OF_INTEREST_ONLY`; `--status DISAPPROVED` (or one of
the other statuses) narrows it.

### conversions

```
adsx conversions
adsx conversions report --from 2026-12-01 --to 2026-12-07
adsx conversions report --from 2026-12-01 --to 2026-12-07 --by-conversion-date
```

Conversion actions (name, category, type, status, primary for goal, counting
type, attribution model), and conversions and value per action name over the
window (`report`).

By default `report` counts each conversion on the day of the ad interaction (the
click), so a conversion that happens days later falls on the click day. With
`--by-conversion-date` each conversion is counted on the day it happened (the
`*_by_conversion_date` metrics, for which the API defines the date as the
conversion date). The two bases give different totals for the same window:
compare like with like. `--show-query` prints the GAQL of either mode.

### changes

```
adsx changes --from 2026-12-10 --limit 500
```

Change history from `change_event`, newest first. Limits enforced by the API and
checked up front: the start date may be at most 29 days back, and the query
needs a LIMIT of at most 10000 (`--limit`, default and maximum 10000). With no
`--from`/`--to` the window is the last 7 days including today. The
query asks for one row more than `--limit`, so a cut list carries the
`truncated` marker with `total_at_least`. A result of exactly 10000 rows, where
no further row can be asked for, is marked too and prints a stderr note. The API
can take a minute or more here even for a small `--limit`.

### audiences

```
adsx audiences --jq 'rows.#(customerMatch==true)#'
```

User lists with type, status, sizeForSearch/sizeForDisplay, membership life span
(days) and `matchRatePercentage` (returned by the API for Customer Match lists
only). `customerMatch` is true for CRM-based lists.

## API version

The default is `v26` (released 2026-10-14, sunset November 2027; checked
2026-12-19 against the
[sunset dates](https://developers.google.com/google-ads/api/docs/sunset-dates)).
Change it with `--api-version`, `ADSX_API_VERSION` or `adsx config set api_version`.
`adsx doctor` reports whether the server accepts the version and its sunset month.

## Exit codes

0 ok, 1 generic/network, 2 auth (401/403), 3 validation (bad GAQL, bad
arguments), 4 not found, 5 rate limited, 6 refused by the read-only guard.
Errors are a JSON envelope on stderr.

## Development

```sh
make build | test | lint | tidy | clean
```

## License

MIT, see the [LICENSE](LICENSE) file.
