// Package ads is the read-only Google Ads REST client.
package ads

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/nicolasacchi/clicore/cierrors"
	clcfg "github.com/nicolasacchi/clicore/config"
	"gopkg.in/yaml.v3"
)

// EnvCredentialsFile is the variable the Google Ads client libraries use to
// locate their YAML configuration.
const EnvCredentialsFile = "GOOGLE_ADS_CONFIGURATION_FILE_PATH"

// scalar decodes any YAML scalar (string or number) as text: customer ids are
// often written unquoted.
type scalar string

func (s *scalar) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind != yaml.ScalarNode {
		return fmt.Errorf("line %d: expected a scalar", n.Line)
	}
	*s = scalar(strings.TrimSpace(n.Value))
	return nil
}

// Credentials are the values of a google-ads.yaml file. Never print them:
// String masks every secret.
type Credentials struct {
	DeveloperToken   string
	ClientID         string
	ClientSecret     string
	RefreshToken     string
	LoginCustomerID  string
	ClientCustomerID string
}

type credsFile struct {
	DeveloperToken   scalar `yaml:"developer_token"`
	ClientID         scalar `yaml:"client_id"`
	ClientSecret     scalar `yaml:"client_secret"`
	RefreshToken     scalar `yaml:"refresh_token"`
	LoginCustomerID  scalar `yaml:"login_customer_id"`
	ClientCustomerID scalar `yaml:"client_customer_id"`
}

// RequiredKeys are the YAML keys the OAuth2 refresh-token grant needs.
// developer_token is optional: Google sunset developer tokens on 2026-09-09
// and the API ignores the header, so it is sent only when the file has one.
var RequiredKeys = []string{"client_id", "client_secret", "refresh_token"}

// ParseCredentials decodes YAML bytes.
func ParseCredentials(b []byte) (Credentials, error) {
	var f credsFile
	if err := yaml.Unmarshal(b, &f); err != nil {
		// yaml errors name lines, never values.
		return Credentials{}, fmt.Errorf("malformed credentials file: %w", err)
	}
	return Credentials{
		DeveloperToken:   string(f.DeveloperToken),
		ClientID:         string(f.ClientID),
		ClientSecret:     string(f.ClientSecret),
		RefreshToken:     string(f.RefreshToken),
		LoginCustomerID:  digits(string(f.LoginCustomerID)),
		ClientCustomerID: digits(string(f.ClientCustomerID)),
	}, nil
}

// Missing returns the names of required keys that are empty.
func (c Credentials) Missing() []string {
	var m []string
	vals := map[string]string{
		"client_id": c.ClientID, "client_secret": c.ClientSecret, "refresh_token": c.RefreshToken,
	}
	for _, k := range RequiredKeys {
		if vals[k] == "" {
			m = append(m, k)
		}
	}
	return m
}

// String masks every secret, so an accidental %v never leaks.
func (c Credentials) String() string {
	return fmt.Sprintf("Credentials{developer_token:%s client_id:%s client_secret:%s refresh_token:%s login_customer_id:%s}",
		clcfg.MaskSecret(c.DeveloperToken), clcfg.MaskSecret(c.ClientID),
		clcfg.MaskSecret(c.ClientSecret), clcfg.MaskSecret(c.RefreshToken), c.LoginCustomerID)
}

// GoString keeps %#v masked too.
func (c Credentials) GoString() string { return c.String() }

// LoadCredentials reads and validates a credentials file.
func LoadCredentials(path string) (Credentials, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return Credentials{}, authErr(fmt.Sprintf("cannot read credentials file: %v", pathErr(err)),
			"set --credentials, "+EnvCredentialsFile+", credentials_file in the config, or create ~/google-ads.yaml")
	}
	c, err := ParseCredentials(b)
	if err != nil {
		return Credentials{}, authErr(err.Error(), "the file must be the standard Google Ads client-library YAML")
	}
	if m := c.Missing(); len(m) > 0 {
		return c, authErr("credentials file lacks keys: "+strings.Join(m, ", "), "")
	}
	return c, nil
}

// ResolveCredentialsPath picks the file: flag, then environment, then the
// config value, then ~/google-ads.yaml. The returned source names the winner.
// An explicit choice is returned even when the file does not exist, so the
// load error names it; the home fallback is returned only if present.
func ResolveCredentialsPath(flagVal, cfgVal string) (path, source string) {
	if flagVal != "" {
		return flagVal, "flag"
	}
	if v := os.Getenv(EnvCredentialsFile); v != "" {
		return v, "env " + EnvCredentialsFile
	}
	if cfgVal != "" {
		return cfgVal, "config credentials_file"
	}
	if home, err := os.UserHomeDir(); err == nil {
		p := filepath.Join(home, "google-ads.yaml")
		if _, err := os.Stat(p); err == nil {
			return p, "default ~/google-ads.yaml"
		}
	}
	return "", ""
}

func authErr(detail, hint string) *cierrors.APIError {
	return &cierrors.APIError{Status: 401, Kind: "auth_failed", Detail: detail, Hint: hint}
}

func pathErr(err error) error {
	if pe, ok := err.(*os.PathError); ok {
		return pe.Err
	}
	return err
}

func digits(s string) string {
	s = strings.NewReplacer("-", "", " ", "").Replace(s)
	for _, r := range s {
		if r < '0' || r > '9' {
			return ""
		}
	}
	return s
}
