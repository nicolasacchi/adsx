package commands

import (
	"strings"
	"testing"
)

func TestAPIVersionAndCustomerResolution(t *testing.T) {
	t.Setenv("ADSX_API_VERSION", "")
	t.Setenv("ADSX_CUSTOMER_ID", "")
	flagAPIVersion, flagCustomer = "", ""
	cfg.APIVersion, cfg.CustomerID = "", ""
	if v, err := apiVersion(); err != nil || v != "v26" {
		t.Errorf("default version: %q %v", v, err)
	}
	cfg.APIVersion = "v25"
	flagAPIVersion = "v24"
	if v, _ := apiVersion(); v != "v24" {
		t.Errorf("flag wins: %q", v)
	}
	flagAPIVersion = "24"
	if _, err := apiVersion(); err == nil {
		t.Error("bad version must fail")
	}
	flagAPIVersion = ""
	cfg.CustomerID = "111"
	if id, _ := customerID("999"); id != "111" {
		t.Errorf("config beats credentials file: %q", id)
	}
	flagCustomer = "222-333"
	if id, _ := customerID("999"); id != "222333" {
		t.Errorf("flag wins: %q", id)
	}
	flagCustomer = "x"
	if _, err := customerID(""); err == nil {
		t.Error("bad customer must fail")
	}
	flagCustomer, cfg.CustomerID = "", ""
}

func TestNoMutateCommand(t *testing.T) {
	for _, c := range rootCmd.Commands() {
		if strings.Contains(strings.ToLower(c.Name()), "mutate") {
			t.Errorf("command %q must not exist", c.Name())
		}
	}
}

func TestReportCommandsRegisteredAndShowQuery(t *testing.T) {
	for _, name := range []string{"campaigns", "disapproved", "conversions", "changes", "audiences"} {
		found := false
		for _, c := range rootCmd.Commands() {
			found = found || c.Name() == name
		}
		if !found {
			t.Errorf("command %q missing", name)
		}
	}
	var buf strings.Builder
	rootCmd.SetOut(&buf)
	rootCmd.SetArgs([]string{"audiences", "--show-query"})
	defer func() { rootCmd.SetOut(nil); rootCmd.SetArgs(nil); flagShowQuery = false }()
	if err := rootCmd.Execute(); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(buf.String(), "SELECT user_list.id") {
		t.Errorf("show-query output: %q", buf.String())
	}
}
