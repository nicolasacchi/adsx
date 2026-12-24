// Package config loads ~/.config/adsx/config.toml. Every key is optional; flags
// and environment variables override it (flag > env > file > default).
package config

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/BurntSushi/toml"
	clcfg "github.com/nicolasacchi/clicore/config"
)

// DefaultAPIVersion is the Google Ads API version used when none is
// configured. v26 was released 2026-10-14 and is sunset in November 2027
// (https://developers.google.com/google-ads/api/docs/sunset-dates, checked
// 2026-12-19).
const DefaultAPIVersion = "v26"

var versionRe = regexp.MustCompile(`^v[0-9]+$`)

// Config is the on-disk shape of config.toml. It holds no secrets: the
// credentials stay in the Google Ads client-library YAML file it points to.
type Config struct {
	// CredentialsFile is the google-ads.yaml path.
	CredentialsFile string `toml:"credentials_file,omitempty" json:"credentials_file"`
	// CustomerID is the default customer (client account) queried.
	CustomerID string `toml:"customer_id,omitempty" json:"customer_id"`
	// APIVersion is the REST version segment, e.g. "v26".
	APIVersion string `toml:"api_version,omitempty" json:"api_version"`
}

// Keys lists the settable keys.
var Keys = []string{"credentials_file", "customer_id", "api_version"}

// Path returns the config path: $ADSX_CONFIG, else
// $XDG_CONFIG_HOME/adsx/config.toml (~/.config/adsx/config.toml).
func Path() string {
	if p := os.Getenv("ADSX_CONFIG"); p != "" {
		return p
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		return filepath.Join(".", "adsx-config.toml")
	}
	return filepath.Join(dir, "adsx", "config.toml")
}

// Load reads path. A missing file yields an empty Config.
func Load(path string) (Config, error) {
	var c Config
	b, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return c, nil
		}
		return c, err
	}
	if _, err := toml.Decode(string(b), &c); err != nil {
		return c, fmt.Errorf("parse %s: %w", path, clcfg.SafeParseError(err))
	}
	return c, nil
}

// Save writes c to path atomically with 0600 permissions.
func Save(path string, c Config) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return clcfg.SaveTOML(path, c)
}

// Encode renders c as TOML.
func Encode(c Config) ([]byte, error) {
	var buf bytes.Buffer
	if err := toml.NewEncoder(&buf).Encode(c); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// Set validates and assigns one key.
func (c *Config) Set(key, value string) error {
	value = strings.TrimSpace(value)
	switch key {
	case "credentials_file":
		c.CredentialsFile = value
	case "customer_id":
		id := NormalizeCustomerID(value)
		if value != "" && id == "" {
			return fmt.Errorf("customer_id must be digits (dashes allowed), got %q", value)
		}
		c.CustomerID = id
	case "api_version":
		if value != "" && !versionRe.MatchString(value) {
			return fmt.Errorf("api_version must look like v26, got %q", value)
		}
		c.APIVersion = value
	default:
		return fmt.Errorf("unknown key %q (valid: %s)", key, strings.Join(Keys, ", "))
	}
	return nil
}

// NormalizeCustomerID strips dashes and spaces; it returns "" unless the
// result is all digits.
func NormalizeCustomerID(s string) string {
	s = strings.NewReplacer("-", "", " ", "").Replace(s)
	if s == "" {
		return ""
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return ""
		}
	}
	return s
}

// ValidVersion reports whether v looks like a REST version segment.
func ValidVersion(v string) bool { return versionRe.MatchString(v) }

// Get returns the value of one key ("" for an unknown key).
func (c Config) Get(key string) string {
	switch key {
	case "credentials_file":
		return c.CredentialsFile
	case "customer_id":
		return c.CustomerID
	case "api_version":
		return c.APIVersion
	}
	return ""
}
