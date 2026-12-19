# CLAUDE.md - adsx

Go CLI for Google Ads, **read-only by construction**. REST API, JSON output,
fleet conventions from clicore (exit codes 2 auth, 3 validation, 4 not found,
5 rate limit, 6 write-locked; `--jq`; row cap under `CLAUDECODE=1`; redaction).

## Layout

| Path | Purpose |
|------|---------|
| `cmd/adsx/main.go` | entrypoint; maps `*cierrors.APIError` to the exit code and a JSON error envelope on stderr |
| `internal/commands/` | cobra commands (`query`, `fields`, `customers`, `doctor`, `config`); `root.go` has the global flags and resolution helpers |
| `internal/reports/` | every named-report GAQL query in one place (`--show-query` prints it), window/limit validation, row post-processing; commands in `internal/commands/reports.go` |
| `internal/ads/client.go` | REST client on `clicore/httpclient`; **the read allow-list** (`IsAllowedRead`) and the transport guard |
| `internal/ads/token.go` | OAuth2 refresh-token grant (own HTTP client, in-memory cache) |
| `internal/ads/creds.go` | google-ads.yaml parsing/lookup; `Credentials.String()` masks secrets |
| `internal/ads/stream.go` | searchStream decoding (keeps only the first N rows, counts the total), row flattening |
| `internal/ads/errors.go` | HTTP status/Google error envelope -> `APIError` |
| `internal/config/` | `~/.config/adsx/config.toml` (credentials_file, customer_id, api_version; no secrets) |

## Rules

- **Never add a mutate call.** Every request path must match `allowed` in `client.go`; `TestReadOnlyAllowList` and `TestClientRefusesNonReadPaths` guard it. Adding an entry needs a deliberate decision.
- The API version is config (`api_version`), default in `internal/config` (`DefaultAPIVersion`). Verify it against Google's sunset-dates page before changing; update `ads.Sunset` too.
- Values pass through as returned (int64 as strings, money in micros): no conversion.
- Never print or log credentials; verbose logs go through `clicore/redact`.
- `googleAds:search` REST rejects `pageSize` (PAGE_SIZE_NOT_SUPPORTED since v26): do not send it.
- Retries: reads only, via `httpclient` (429/5xx/network on allow-listed calls).
- Build with `make install`, never `go install`.
- Command tests run the cobra tree against a fake server through `testBaseURL`/`testTokenURL` (package variables, no flag or env var on purpose: the bearer token must never be sendable to another host).
- clicore's `httpclient` buffers the response body, so `searchStream` is read whole; only decoding is bounded by `--limit`.
