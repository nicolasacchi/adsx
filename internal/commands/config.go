package commands

import (
	"github.com/nicolasacchi/adsx/internal/ads"
	"github.com/nicolasacchi/adsx/internal/config"
	"github.com/spf13/cobra"
)

var configCmd = &cobra.Command{Use: "config", Short: "Show or change the adsx configuration"}

var configShowCmd = &cobra.Command{
	Use:   "show",
	Short: "Print the config file as TOML plus the effective values (no secrets are stored here)",
	RunE: func(cmd *cobra.Command, args []string) error {
		v, err := apiVersion()
		if err != nil {
			return err
		}
		return emit(cmd, map[string]any{
			"path": configPath(),
			"file": cfg,
			"effective": map[string]any{
				"api_version": v,
			},
		})
	},
}

var configSetCmd = &cobra.Command{
	Use:   "set <key> <value>",
	Short: "Set credentials_file, customer_id or api_version in the config file",
	Args:  cobra.ExactArgs(2),
	RunE: func(cmd *cobra.Command, args []string) error {
		c := cfg
		if err := c.Set(args[0], args[1]); err != nil {
			return ads.ValidationErr(err.Error(), "")
		}
		if err := config.Save(configPath(), c); err != nil {
			return err
		}
		return emit(cmd, map[string]any{"written": configPath(), "key": args[0], "value": c.Get(args[0])})
	},
}

func init() {
	configCmd.AddCommand(configShowCmd, configSetCmd)
	rootCmd.AddCommand(configCmd)
}
