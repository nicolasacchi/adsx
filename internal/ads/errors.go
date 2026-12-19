package ads

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/nicolasacchi/clicore/cierrors"
	"github.com/nicolasacchi/clicore/redact"
)

// googleError is the Google API error envelope.
type googleError struct {
	Error struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Status  string `json:"status"`
		Details []struct {
			Errors []struct {
				ErrorCode map[string]any `json:"errorCode"`
				Message   string         `json:"message"`
			} `json:"errors"`
		} `json:"details"`
	} `json:"error"`
}

// MapHTTPError turns a non-2xx response into a canonical APIError:
// 401/403 -> exit 2, 400 (bad GAQL, bad arguments) -> 3, 404 -> 4, 429 -> 5.
func MapHTTPError(status int, body []byte) *cierrors.APIError {
	var ge googleError
	b := body
	// searchStream wraps errors in an array.
	if t := strings.TrimSpace(string(b)); strings.HasPrefix(t, "[") {
		var arr []googleError
		if json.Unmarshal(b, &arr) == nil && len(arr) > 0 {
			ge = arr[0]
		}
	} else {
		_ = json.Unmarshal(b, &ge)
	}
	detail := ge.Error.Message
	if detail == "" {
		detail = fmt.Sprintf("HTTP %d", status)
	}
	var codes []string
	for _, d := range ge.Error.Details {
		for _, e := range d.Errors {
			for k, v := range e.ErrorCode {
				codes = append(codes, fmt.Sprintf("%s=%v", k, v))
			}
			if len(codes) >= 3 {
				break
			}
		}
	}
	if len(codes) > 0 {
		detail += " [" + strings.Join(codes, ", ") + "]"
	}
	if ge.Error.Status != "" {
		detail = ge.Error.Status + ": " + detail
	}
	e := &cierrors.APIError{Status: status, Kind: cierrors.KindForStatus(status), Detail: redact.Body([]byte(detail))}
	switch status {
	case 401:
		e.Hint = "the access token was rejected: check the credentials file (adsx doctor)"
		if strings.Contains(detail, "CUSTOMER_NOT_FOUND") {
			e.Hint = "customer id not found or not reachable with these credentials (adsx customers list)"
		}
	case 403:
		e.Hint = "check the developer token level, the login_customer_id and that the user can access this customer (adsx doctor)"
	case 400:
		e.Hint = "check the GAQL with 'adsx fields <resource>'"
		if strings.Contains(detail, "UNSUPPORTED_VERSION") {
			e.Hint = "this API version is no longer supported: set api_version to a current one (adsx doctor)"
		}
	case 404:
		e.Hint = "unknown API version or customer: check api_version (adsx doctor)"
	case 429:
		e.Hint = "quota exhausted: retry later or lower the request rate"
	}
	return e
}

func validationErr(detail, hint string) *cierrors.APIError {
	return &cierrors.APIError{Status: 400, Kind: "validation", Detail: detail, Hint: hint}
}

// ValidationErr builds a canonical bad-arguments error (exit 3).
func ValidationErr(detail, hint string) *cierrors.APIError { return validationErr(detail, hint) }
