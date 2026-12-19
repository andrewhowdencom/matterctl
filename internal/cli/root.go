package cli

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"time"

	"github.com/adrg/xdg"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	"github.com/andrewhowdencom/matterctl/internal/app"
)

// NewCommand constructs an independent command tree and configuration instance.
func NewCommand() (*cobra.Command, error) {
	config := viper.New()
	config.SetEnvPrefix("MATTERCTL")
	config.SetEnvKeyReplacer(strings.NewReplacer(".", "_", "-", "_"))
	config.AutomaticEnv()

	var configFile string
	var logger *slog.Logger
	root := &cobra.Command{
		Use:           "matterctl",
		Short:         "Manage Matter devices and local automation",
		Version:       buildVersion(),
		SilenceUsage:  true,
		SilenceErrors: true,
		PersistentPreRunE: func(cmd *cobra.Command, _ []string) error {
			if err := readConfig(config, configFile); err != nil {
				return err
			}
			// Preserve flag > environment > YAML precedence across the old and new names.
			if cmd.Flags().Changed("automation.bindings") && !cmd.Flags().Changed("automation.path") {
				config.Set("automation.path", config.GetString("automation.bindings"))
			}
			// Resolve a relative YAML path beside config.yaml, including in the container.
			for _, key := range []string{"automation.directory", "automation.path", "automation.bindings"} {
				env := "MATTERCTL_" + strings.ToUpper(strings.ReplaceAll(key, ".", "_"))
				if key == "automation.path" && (cmd.Flags().Changed("automation.bindings") || os.Getenv("MATTERCTL_AUTOMATION_BINDINGS") != "") {
					continue
				}
				if config.InConfig(key) && !cmd.Flags().Changed(key) && os.Getenv(env) == "" {
					if path := config.GetString(key); path != "" && !filepath.IsAbs(path) {
						config.Set(key, filepath.Join(filepath.Dir(config.ConfigFileUsed()), path))
					}
				}
			}
			var level slog.Level
			if err := level.UnmarshalText([]byte(config.GetString("log.level"))); err != nil {
				return fmt.Errorf("invalid log level: %w", err)
			}
			logger = slog.New(slog.NewTextHandler(cmd.ErrOrStderr(), &slog.HandlerOptions{Level: level}))
			return nil
		},
	}
	root.PersistentFlags().StringVar(&configFile, "config", "", "Configuration file (default: $XDG_CONFIG_HOME/matterctl/config.yaml)")
	root.PersistentFlags().String("log-level", "info", "Log level: debug, info, warn, or error")
	root.PersistentFlags().String("server.url", "http://127.0.0.1:8081", "matterctl service URL (MATTERCTL_SERVER_URL)")
	root.PersistentFlags().String("automation.directory", filepath.Join(xdg.ConfigHome, "matterctl", "automations"), "Starlark rule directory (MATTERCTL_AUTOMATION_DIRECTORY)")
	root.PersistentFlags().String("automation.path", "", "Automation instances and endpoints (default: automations.yaml beside history.db, MATTERCTL_AUTOMATION_PATH)")
	root.PersistentFlags().String("automation.bindings", "", "Legacy automation file path")
	if err := root.PersistentFlags().MarkDeprecated("automation.bindings", "use --automation.path"); err != nil {
		return nil, err
	}
	root.PersistentFlags().String("history.path", filepath.Join(xdg.StateHome, "matterctl", "history.db"), "Durable history database (MATTERCTL_HISTORY_PATH)")
	root.PersistentFlags().Duration("request.timeout", 5*time.Second, "CLI request deadline (MATTERCTL_REQUEST_TIMEOUT)")
	root.PersistentFlags().String("output", "text", "Output format: text or json (MATTERCTL_OUTPUT)")
	if err := config.BindEnv("automation.path", "MATTERCTL_AUTOMATION_PATH", "MATTERCTL_AUTOMATION_BINDINGS"); err != nil {
		return nil, err
	}
	if err := config.BindPFlag("log.level", root.PersistentFlags().Lookup("log-level")); err != nil {
		return nil, fmt.Errorf("bind log level: %w", err)
	}
	for _, name := range []string{"server.url", "automation.directory", "automation.path", "automation.bindings", "history.path", "request.timeout", "output"} {
		if err := config.BindPFlag(name, root.PersistentFlags().Lookup(name)); err != nil {
			return nil, fmt.Errorf("bind %s: %w", name, err)
		}
	}

	serve := &cobra.Command{
		Use:     "serve",
		Short:   "Serve the matterctl API and browser interface",
		Example: "  matterctl serve\n  matterctl serve --http.address 127.0.0.1:8081",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			programs, err := configuredPrograms(cmd.Context(), config)
			if err != nil {
				return err
			}
			if err := programs.Migrate(); err != nil {
				return err
			}
			return app.Serve(cmd.Context(), config.GetString("http.address"), config.GetString("matter.url"), programs, config.GetString("history.path"), logger)
		},
	}
	serve.Flags().String("http.address", ":8081", "HTTP listen address (MATTERCTL_HTTP_ADDRESS)")
	serve.Flags().String("matter.url", "ws://127.0.0.1:5580/ws", "Upstream Matter Server URL (MATTERCTL_MATTER_URL)")
	if err := config.BindPFlag("http.address", serve.Flags().Lookup("http.address")); err != nil {
		return nil, fmt.Errorf("bind HTTP address: %w", err)
	}
	if err := config.BindPFlag("matter.url", serve.Flags().Lookup("matter.url")); err != nil {
		return nil, fmt.Errorf("bind Matter Server URL: %w", err)
	}
	root.AddCommand(serverCommand(config), deviceCommand(config), eventCommand(config), automationCommand(config), historyCommand(config))
	root.AddCommand(serve, &cobra.Command{
		Use:   "version",
		Short: "Print the build version",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			_, err := fmt.Fprintln(cmd.OutOrStdout(), root.Version)
			return err
		},
	})
	return root, nil
}

func readConfig(config *viper.Viper, filename string) error {
	if filename != "" {
		config.SetConfigFile(filename)
	} else {
		config.SetConfigName("config")
		config.SetConfigType("yaml")
		config.AddConfigPath(filepath.Join(xdg.ConfigHome, "matterctl"))
		for _, directory := range xdg.ConfigDirs {
			config.AddConfigPath(filepath.Join(directory, "matterctl"))
		}
	}
	if err := config.ReadInConfig(); err != nil {
		var missing viper.ConfigFileNotFoundError
		if filename == "" && errors.As(err, &missing) {
			return nil
		}
		return fmt.Errorf("read configuration: %w", err)
	}
	return nil
}

func buildVersion() string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return "devel"
	}
	version := info.Main.Version
	for _, setting := range info.Settings {
		if setting.Key == "vcs.revision" {
			version += " (" + setting.Value + ")"
		}
		if setting.Key == "vcs.modified" && setting.Value == "true" {
			version += " dirty"
		}
	}
	return version
}
