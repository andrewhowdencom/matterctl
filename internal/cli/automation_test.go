package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/andrewhowdencom/matterctl/internal/api"
)

func TestAutomationReplayPreviewsWithoutService(t *testing.T) {
	directory := t.TempDir()
	rules := filepath.Join(directory, "rules.star")
	if err := os.WriteFile(rules, []byte(`
den = input("light","power.toggle")
button = input("button","switch")
on(short_release(button), lambda event: [toggle(den)])
`), 0o600); err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(directory, "config.yaml")
	if err := os.WriteFile(config, []byte(`automation:
  directory: .
  path: automations.yaml
`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(directory, "automations.yaml"), []byte(`automations:
  - id: test
    type: rules
    inputs:
      light: [{device: Den Light, endpoint: 1}]
      button: [{device: 2, endpoint: 9}]
`), 0o600); err != nil {
		t.Fatal(err)
	}
	recording := filepath.Join(directory, "events.ndjson")
	var events bytes.Buffer
	for _, sample := range []struct {
		kind string
		id   api.NodeID
		data any
	}{
		{"inventory", "", api.Inventory{Ready: true, Devices: []api.Device{
			{NodeID: "1", Available: true, Label: "Den Light", Endpoints: []api.Endpoint{{ID: 1, Capabilities: []string{"power.toggle"}}}},
			{NodeID: "2", Available: true, Endpoints: []api.Endpoint{{ID: 9, ServerClusters: []api.Cluster{{ID: 59}}}}},
		}}},
		{"node_event", "2", map[string]any{"endpoint_id": 9, "cluster_id": 59, "event_id": 3}},
	} {
		data, err := json.Marshal(sample.data)
		if err != nil {
			t.Fatal(err)
		}
		if err := json.NewEncoder(&events).Encode(api.Event{Type: sample.kind, NodeID: sample.id, Data: data, ObservedAt: time.Date(2026, 11, 3, 16, 40, 20, 0, time.UTC)}); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(recording, events.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	command, err := NewCommand()
	if err != nil {
		t.Fatal(err)
	}
	var output bytes.Buffer
	command.SetOut(&output)
	command.SetErr(&output)
	command.SetArgs([]string{"--config", config, "automation", "replay", "test", recording})
	if err := command.Execute(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(output.String(), "button.short_press node=2 endpoint=9 -> toggle(node=1 endpoint=1)") {
		t.Fatalf("unexpected preview: %s", output.String())
	}
}

func TestAutomationRejectsInlineInputs(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte(`automations:
  - id: test
    type: button-power
    parameters: {power: "on"}
    inputs:
      button: {device: 2, endpoint: 9}
`), 0600); err != nil {
		t.Fatal(err)
	}
	cmd, err := NewCommand()
	if err != nil {
		t.Fatal(err)
	}
	cmd.SetArgs([]string{"--config", path, "automation", "check"})
	if err := cmd.Execute(); err == nil || !strings.Contains(err.Error(), "automations.yaml") {
		t.Fatalf("expected migration guidance, got %v", err)
	}
}

func TestAutomationPathPrecedence(t *testing.T) {
	dir := t.TempDir()
	good := filepath.Join(dir, "selected.yaml")
	bad := filepath.Join(dir, "bad.yaml")
	if err := os.WriteFile(good, []byte(`automations:
  - id: selected
    type: button-power
    parameters: {power: "on"}
`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bad, []byte("["), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, config, env, legacyEnv string
		flags                        []string
	}{
		{"old key", "bindings: selected.yaml", "", "", nil},
		{"new key", "path: selected.yaml, bindings: bad.yaml", "", "", nil},
		{"old env", "path: bad.yaml", "", good, nil},
		{"new env", "bindings: bad.yaml", good, bad, nil},
		{"old flag", "path: bad.yaml", bad, "", []string{"--automation.bindings", good}},
		{"new flag", "bindings: bad.yaml", "", bad, []string{"--automation.path", good}},
		{"both flags", "path: bad.yaml", "", "", []string{"--automation.path", good, "--automation.bindings", bad}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("MATTERCTL_AUTOMATION_PATH", tc.env)
			t.Setenv("MATTERCTL_AUTOMATION_BINDINGS", tc.legacyEnv)
			config := filepath.Join(dir, "config.yaml")
			if err := os.WriteFile(config, []byte("automation: {"+tc.config+"}\n"), 0600); err != nil {
				t.Fatal(err)
			}
			cmd, err := NewCommand()
			if err != nil {
				t.Fatal(err)
			}
			cmd.SetArgs(append([]string{"--config", config, "automation", "check", "selected"}, tc.flags...))
			if err := cmd.Execute(); err != nil {
				t.Fatal(err)
			}
		})
	}
}
