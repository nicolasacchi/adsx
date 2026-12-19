package commands

import (
	"os"
	"testing"
)

// TestMain keeps the suite independent of the developer's machine: HOME and the
// config directory point at an empty temp dir and the variables adsx reads are
// cleared. Tests that need a value set it with t.Setenv.
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "adsx-test-home-")
	if err != nil {
		panic(err)
	}
	for _, k := range []string{"ADSX_CONFIG", "ADSX_CUSTOMER_ID", "ADSX_API_VERSION", "GOOGLE_ADS_CONFIGURATION_FILE_PATH", "XDG_CONFIG_HOME"} {
		_ = os.Unsetenv(k)
	}
	_ = os.Setenv("HOME", dir)
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}
