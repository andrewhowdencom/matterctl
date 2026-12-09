package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/mattn/go-isatty"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	"github.com/andrewhowdencom/matterctl/internal/api"
)

func removeCommand(config *viper.Viper) *cobra.Command {
	var skipConfirmation bool
	command := &cobra.Command{
		Use:     "remove <node-id-or-label>",
		Short:   "Remove a Matter device from this controller",
		Long:    "Remove one online or offline Matter node from this controller by node ID or exact node label. Endpoint labels are not accepted. Removing a bridge removes all devices it exposes to this controller. The device is not factory-reset or removed from Google Home. If it cannot be reached, only the controller's record is removed. If removal cannot be confirmed, check device list before trying again.",
		Example: "  matterctl device remove 'Den Light'\n  matterctl device remove 42 --skip-confirmation --output json",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			service, format, err := configuredClient(config)
			if err != nil {
				return err
			}
			input := cmd.InOrStdin()
			if !skipConfirmation {
				file, ok := input.(*os.File)
				if format == "json" || !ok || (!isatty.IsTerminal(file.Fd()) && !isatty.IsCygwinTerminal(file.Fd())) {
					return errors.New("noninteractive or JSON removal requires --skip-confirmation")
				}
			}
			ctx := cmd.Context()
			inventory, err := service.Inventory(ctx)
			if err != nil {
				return err
			}
			device, err := resolveRemovalTarget(args[0], inventory.Devices)
			if err != nil {
				return err
			}
			if !skipConfirmation {
				consent, err := confirmRemoval(ctx, input, cmd.ErrOrStderr(), device)
				if err != nil {
					return err
				}
				if !consent {
					_, err := fmt.Fprintln(cmd.ErrOrStderr(), "Removal canceled.")
					return err
				}
			}
			if _, err := fmt.Fprintf(cmd.ErrOrStderr(), "Removing %s from this controller…\n", removalIdentity(device, "")); err != nil {
				return err
			}
			result, err := service.Remove(ctx, device.NodeID)
			if err != nil {
				return err
			}
			if format == "json" {
				return printJSON(cmd.OutOrStdout(), result)
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "Removed %s from this controller.\n", removalIdentity(device, ""))
			return err
		},
	}
	command.Flags().BoolVar(&skipConfirmation, "skip-confirmation", false, "Skip the prompt (required for noninteractive and JSON output)")
	return command
}

func resolveRemovalTarget(target string, devices []api.Device) (api.Device, error) {
	id, idErr := api.ParseNodeID(target)
	var matches []api.Device
	for _, device := range devices {
		if idErr == nil && device.NodeID == id || idErr != nil && target != "" && device.Label == target {
			matches = append(matches, device)
		}
	}
	switch len(matches) {
	case 0:
		return api.Device{}, fmt.Errorf("%w: %q; use a node ID or exact node label from device list", api.ErrNotFound, target)
	case 1:
		return matches[0], nil
	default:
		ids := make([]string, 0, len(matches))
		for _, device := range matches {
			ids = append(ids, string(device.NodeID))
		}
		return api.Device{}, fmt.Errorf("%w (matches: %s)", api.ErrAmbiguous, strings.Join(ids, ", "))
	}
}

func removalIdentity(device api.Device, status string) string {
	node := "node " + string(device.NodeID)
	name := device.Label
	if name == "" {
		name = device.Product
	}
	if name == "" {
		if status != "" {
			return node + " (" + status + ")"
		}
		return node
	}
	if status != "" {
		node += ", " + status
	}
	return fmt.Sprintf("%q (%s)", name, node)
}

func confirmRemoval(ctx context.Context, input io.Reader, output io.Writer, device api.Device) (bool, error) {
	state := "available"
	if !device.Available {
		state = "offline"
	}
	if _, err := fmt.Fprintf(output, "Remove %s from this controller?\n", removalIdentity(device, state)); err != nil {
		return false, err
	}
	if device.IsBridge {
		if _, err := fmt.Fprintln(output, "This removes the whole bridge and all devices it exposes to this controller."); err != nil {
			return false, err
		}
	}
	if _, err := fmt.Fprint(output, "If unreachable, only this controller's record is removed. Google Home is not affected.\nAutomations that use this device may stop. Continue? [y/N] "); err != nil {
		return false, err
	}
	// A terminal read can block until Enter; allow Ctrl-C to stop the command.
	type answer struct {
		yes bool
		err error
	}
	read := make(chan answer, 1)
	go func() {
		line, err := bufio.NewReaderSize(input, 32).ReadSlice('\n')
		if errors.Is(err, io.EOF) || errors.Is(err, bufio.ErrBufferFull) {
			read <- answer{} // No complete, affirmative answer.
			return
		}
		value := strings.ToLower(strings.TrimSpace(string(line)))
		read <- answer{yes: value == "y" || value == "yes", err: err}
	}()
	select {
	case <-ctx.Done():
		return false, ctx.Err()
	case reply := <-read:
		return reply.yes, reply.err
	}
}
