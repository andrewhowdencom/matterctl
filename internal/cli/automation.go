package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/go-viper/mapstructure/v2"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	"github.com/andrewhowdencom/matterctl/internal/api"
	"github.com/andrewhowdencom/matterctl/internal/automation"
)

func automationCommand(config *viper.Viper) *cobra.Command {
	command := &cobra.Command{Use: "automation", Short: "Inspect, pause, and preview automation instances"}
	command.AddCommand(&cobra.Command{
		Use: "list", Short: "List loaded automation instances and status", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			service, format, err := configuredClient(config)
			if err != nil {
				return err
			}
			instances, err := service.Automations(cmd.Context())
			if err != nil {
				return err
			}
			if format == "json" {
				return printJSON(cmd.OutOrStdout(), instances)
			}
			if len(instances) == 0 {
				_, err = fmt.Fprintln(cmd.OutOrStdout(), "No automation instances loaded.")
				return err
			}
			for _, item := range instances {
				if _, err := fmt.Fprintf(cmd.OutOrStdout(), "%s (%s) status=%s rules=%d revision=%s", item.ID, item.Name, item.Status, item.Rules, item.Revision); err != nil {
					return err
				}
				for _, b := range item.Bindings {
					if b.Error != "" {
						if _, err := fmt.Fprintf(cmd.OutOrStdout(), " %s[%s/%d]=%q", b.Role, b.Device, b.Endpoint, b.Error); err != nil {
							return err
						}
					}
				}
				if item.Error != "" {
					if _, err := fmt.Fprintf(cmd.OutOrStdout(), " error=%q", item.Error); err != nil {
						return err
					}
				}
				if _, err := fmt.Fprintln(cmd.OutOrStdout()); err != nil {
					return err
				}
			}
			return nil
		},
	})
	for _, action := range []struct {
		name   string
		paused bool
	}{{"pause", true}, {"resume", false}} {
		command.AddCommand(&cobra.Command{
			Use: action.name + " <id>", Short: action.name + " an automation instance", Args: cobra.ExactArgs(1),
			RunE: func(cmd *cobra.Command, args []string) error {
				service, format, err := configuredClient(config)
				if err != nil {
					return err
				}
				item, err := service.SetAutomationPaused(cmd.Context(), args[0], action.paused)
				if err != nil {
					return err
				}
				if format == "json" {
					return printJSON(cmd.OutOrStdout(), item)
				}
				_, err = fmt.Fprintf(cmd.OutOrStdout(), "%s: %s\n", item.ID, item.Status)
				return err
			},
		})
	}
	command.AddCommand(&cobra.Command{
		Use: "check [id]", Short: "Check configured instances and their definitions", Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			var count, programs int
			if len(args) == 1 {
				engine, err := loadAutomation(cmd.Context(), config, args[0])
				if err != nil {
					return err
				}
				count, programs = engine.RuleCount(), 1
			} else {
				loaded, err := configuredPrograms(cmd.Context(), config)
				if err != nil {
					return err
				}
				programs = len(loaded.Programs)
				for _, program := range loaded.Programs {
					if program.Info.Error != "" {
						return fmt.Errorf("%s: %s", program.Info.ID, program.Info.Error)
					}
					count += program.Engine.RuleCount()
				}
			}
			format, err := automationFormat(config)
			if err != nil {
				return err
			}
			if format == "json" {
				return json.NewEncoder(cmd.OutOrStdout()).Encode(struct {
					Programs int `json:"programs"`
					Rules    int `json:"rules"`
				}{programs, count})
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "Registered %d rules across %d automation instances\n", count, programs)
			return err
		},
	})
	command.AddCommand(&cobra.Command{
		Use: "replay <id> <events.ndjson>", Short: "Preview action plans from recorded event frames", Args: cobra.ExactArgs(2),
		Example: "  matterctl automation replay den-presence events.ndjson\n  matterctl automation replay den-presence - < events.ndjson",
		RunE: func(cmd *cobra.Command, args []string) error {
			engine, err := loadAutomation(cmd.Context(), config, args[0])
			if err != nil {
				return err
			}
			format, err := automationFormat(config)
			if err != nil {
				return err
			}
			input := cmd.InOrStdin()
			if args[1] != "-" {
				file, err := os.Open(args[1])
				if err != nil {
					return fmt.Errorf("open event recording: %w", err)
				}
				defer func() { _ = file.Close() }()
				input = file
			}
			return replayAutomation(cmd.Context(), input, cmd.OutOrStdout(), engine, format)
		},
	})
	command.AddCommand(&cobra.Command{
		Use: "watch <id>", Short: "Preview action plans from the live event stream", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			engine, err := loadAutomation(cmd.Context(), config, args[0])
			if err != nil {
				return err
			}
			service, format, err := configuredClient(config)
			if err != nil {
				return err
			}
			err = service.Watch(cmd.Context(), "", func(event api.Event) error {
				return previewEvent(cmd.Context(), cmd.OutOrStdout(), engine, event, format)
			})
			if errors.Is(cmd.Context().Err(), context.Canceled) {
				return nil
			}
			return err
		},
	})
	return command
}

func configuredPrograms(ctx context.Context, config *viper.Viper) (*automation.ProgramSet, error) {
	// Legacy instances are joined with their assignments during the first service start.
	var legacy []automation.Config
	if err := config.UnmarshalKey("automations", &legacy, func(c *mapstructure.DecoderConfig) { c.ErrorUnused = true }); err != nil {
		return nil, fmt.Errorf("read legacy automations (put instances and assignments in automations.yaml): %w", err)
	}
	directory := config.GetString("automation.directory")
	path := config.GetString("automation.path")
	if path == "" {
		path = config.GetString("automation.bindings")
	}
	if path == "" {
		return automation.LoadDefaultPrograms(ctx, directory, legacy, filepath.Dir(config.GetString("history.path")))
	}
	return automation.LoadPrograms(ctx, directory, legacy, path)
}

func loadAutomation(ctx context.Context, config *viper.Viper, id string) (*automation.Engine, error) {
	set, err := configuredPrograms(ctx, config)
	if err != nil {
		return nil, err
	}
	for _, p := range set.Programs {
		if p.Info.ID == id {
			if p.Info.Error != "" {
				return nil, fmt.Errorf("%s: %s", id, p.Info.Error)
			}
			return p.Engine, nil
		}
	}
	return nil, fmt.Errorf("unknown automation instance %q", id)
}

func automationFormat(config *viper.Viper) (string, error) {
	format := config.GetString("output")
	if format != "text" && format != "json" {
		return "", fmt.Errorf("output must be text or json")
	}
	return format, nil
}

func replayAutomation(ctx context.Context, input io.Reader, output io.Writer, engine *automation.Engine, format string) error {
	scanner := bufio.NewScanner(input)
	scanner.Buffer(make([]byte, 4096), 16<<20)
	line := 0
	for scanner.Scan() {
		line++
		if len(strings.TrimSpace(scanner.Text())) == 0 {
			continue
		}
		var event api.Event
		if err := json.Unmarshal(scanner.Bytes(), &event); err != nil || event.Type == "" || event.Data == nil {
			return fmt.Errorf("invalid event on line %d", line)
		}
		if err := previewEvent(ctx, output, engine, event, format); err != nil {
			return fmt.Errorf("event on line %d: %w", line, err)
		}
	}
	if err := scanner.Err(); err != nil {
		return fmt.Errorf("read event recording: %w", err)
	}
	return nil
}

func previewEvent(ctx context.Context, output io.Writer, engine *automation.Engine, event api.Event, format string) error {
	firings, err := engine.Feed(ctx, event)
	if err != nil {
		return err
	}
	for _, firing := range firings {
		if format == "json" {
			if err := json.NewEncoder(output).Encode(firing); err != nil {
				return err
			}
			continue
		}
		parts := make([]string, 0, len(firing.Actions))
		for _, action := range firing.Actions {
			detail := fmt.Sprintf("%s(node=%s endpoint=%d", action.Kind, action.NodeID, action.Endpoint)
			if action.Value != nil {
				detail += fmt.Sprintf(" value=%v", action.Value)
			}
			parts = append(parts, detail+")")
		}
		for _, b := range firing.Skipped {
			parts = append(parts, fmt.Sprintf("skipped(%s=%s/%d reason=%q)", b.Role, b.Device, b.Endpoint, b.Error))
		}
		steps := ""
		if firing.Signal.Kind == "wheel.turn" {
			steps = fmt.Sprintf(" steps=%+d", firing.Signal.Steps)
		}
		if _, err := fmt.Fprintf(output, "%s rule=%d %s node=%s endpoint=%d%s -> %s\n",
			firing.Signal.ObservedAt.Format(time.RFC3339), firing.Rule, firing.Signal.Kind,
			firing.Signal.NodeID, firing.Signal.Endpoint, steps, strings.Join(parts, ", ")); err != nil {
			return err
		}
	}
	return nil
}
