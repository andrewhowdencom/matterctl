package automation

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/andrewhowdencom/matterctl/internal/api"
)

type automationExecutor func(context.Context, Action) error

func (f automationExecutor) Execute(ctx context.Context, a Action) error { return f(ctx, a) }

type automationSource struct {
	api.DeviceSource
	events chan api.Event
}

func (s automationSource) Watch(context.Context, string) (<-chan api.Event, error) {
	return s.events, nil
}

func TestIndependentTargetsAndOrderedExecution(t *testing.T) {
	c := Config{ID: "hold", Type: "bilresa-two-button-lights", Parameters: map[string]any{"brightness": 100, "kelvin": 4000}}
	path := t.TempDir() + "/automations.yaml"
	inputs := buttonInputs()
	inputs["targets"] = []api.EndpointBinding{endpoint("1", 1), endpoint("4", 1)}
	if err := writeLegacyBindings(t, path, map[string]api.BindingInputs{c.ID: inputs}); err != nil {
		t.Fatal(err)
	}
	programs, err := LoadPrograms(t.Context(), "../../examples", []Config{c}, path)
	if err != nil {
		t.Fatal(err)
	}
	manager, err := NewManager(t.Context(), programs, &pauseMemory{}, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	inv := sampleInventoryData(false)
	inv.Devices = append(inv.Devices, api.Device{NodeID: "4", Available: true, Endpoints: []api.Endpoint{lightEndpoint(1)}})
	stream := make(chan api.Event, 3)
	stream <- sampleEvent("inventory", "", inv)
	stream <- switchEvent(9, 2, nil)
	stream <- switchEvent(9, 2, nil)
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	slow := make(chan struct{}, 2)
	fast := make(chan string, 6)
	release := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		manager.Run(ctx, automationSource{events: stream}, automationExecutor(func(ctx context.Context, a Action) error {
			if a.NodeID == "1" {
				slow <- struct{}{}
				select {
				case <-release:
				case <-ctx.Done():
				}
				return errors.New("unresponsive")
			}
			fast <- a.Kind
			return nil
		}))
	}()
	select {
	case <-slow:
	case <-ctx.Done():
		t.Fatal("missing slow target")
	}
	for range 2 {
		for _, want := range []string{"power", "brightness", "colour_temperature"} {
			select {
			case got := <-fast:
				if got != want {
					t.Fatalf("got %s want %s", got, want)
				}
			case <-ctx.Done():
				t.Fatal("healthy target blocked")
			}
		}
	}
	if len(slow) != 0 {
		t.Fatal("same target ran concurrently")
	}
	close(release)
	select {
	case <-slow:
	case <-ctx.Done():
		t.Fatal("second press did not execute after failure")
	}
	cancel()
	close(stream)
	<-done
}
