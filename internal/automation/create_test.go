package automation

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/andrewhowdencom/matterctl/internal/api"
)

func emptyManager(t *testing.T, path string) *Manager {
	t.Helper()
	set, err := LoadPrograms(t.Context(), "../../examples", nil, path)
	if err != nil {
		t.Fatal(err)
	}
	m, err := NewManager(t.Context(), set, &pauseMemory{values: map[string]bool{}}, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func TestCreateFirstAutomationOnRunningStream(t *testing.T) {
	path := filepath.Join(t.TempDir(), "automations.yaml")
	m := emptyManager(t, path)
	types, err := m.AutomationTypes(t.Context())
	if err != nil || !slices.Contains(types, "button-power") || !slices.Contains(types, "bilresa-two-button-lights") {
		t.Fatalf("types %v: %v", types, err)
	}
	draft := api.AutomationDraft{ID: "den", Name: "Den bright", Type: "bilresa-two-button-lights"}
	preview, err := m.PreviewAutomation(t.Context(), draft)
	if err != nil || !slices.Equal(preview.Missing, []string{"brightness", "kelvin"}) {
		t.Fatalf("missing parameters: %+v %v", preview, err)
	}
	draft.Parameters = map[string]any{"brightness": float64(85), "kelvin": float64(4000)}
	preview, err = m.PreviewAutomation(t.Context(), draft)
	if err != nil || len(preview.Bindings) != 2 || !preview.Bindings[0].Source || !preview.Bindings[1].Many {
		t.Fatalf("preview: %+v %v", preview, err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) || len(m.instances) != 0 {
		t.Fatal("preview mutated state")
	}

	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	stream := make(chan api.Event)
	actions := make(chan Action, 6)
	done := make(chan struct{})
	go func() {
		defer close(done)
		m.Run(ctx, automationSource{events: stream}, automationExecutor(func(_ context.Context, a Action) error {
			actions <- a
			return nil
		}))
	}()
	defer func() { cancel(); close(stream); <-done }()
	send := func(event api.Event) {
		t.Helper()
		select {
		case stream <- event:
		case <-ctx.Done():
			t.Fatal("event stream stalled")
		}
	}
	send(sampleEvent("inventory", "", sampleInventoryData(false)))
	// An unbuffered second event ensures the inventory has been consumed.
	send(switchEvent(9, 2, nil))
	draft.Inputs = api.BindingInputs{"button": {endpoint("2", 9)}, "targets": {endpoint("1", 1)}}
	created, err := m.CreateAutomation(ctx, draft)
	if err != nil || created.Status != "active" {
		t.Fatalf("create: %+v %v", created, err)
	}
	send(switchEvent(9, 2, nil))
	for _, want := range []any{"on", int64(85), int64(4000)} {
		select {
		case action := <-actions:
			if action.Value != want || action.NodeID != "1" {
				t.Fatalf("action %+v, want %v", action, want)
			}
		case <-ctx.Done():
			t.Fatal("created automation did not run")
		}
	}
	if _, err := m.CreateAutomation(ctx, draft); !errors.Is(err, api.ErrAutomationExists) {
		t.Fatalf("duplicate: %v", err)
	}
	reloaded := emptyManager(t, path)
	if len(reloaded.instances) != 1 || reloaded.instances[0].info.Revision != created.Revision {
		t.Fatal("saved instance changed after restart")
	}
}

func TestCreateRejectsInvalidOrUnsavedInstance(t *testing.T) {
	path := filepath.Join(t.TempDir(), "automations.yaml")
	m := emptyManager(t, path)
	m.baseline.applyInventory(sampleInventoryData(false))
	draft := api.AutomationDraft{ID: "test", Type: "button-power", Parameters: map[string]any{"power": "off"}}
	for _, bad := range []api.AutomationDraft{
		{ID: "../test", Type: draft.Type, Parameters: draft.Parameters},
		{ID: "test", Type: "../test"},
		{ID: "test", Type: "missing"},
		{ID: "test", Type: draft.Type},
		{ID: "test", Type: draft.Type, Parameters: map[string]any{"power": true}},
		{ID: "test", Type: draft.Type, Parameters: draft.Parameters, Inputs: api.BindingInputs{"button": nil}},
		{ID: "test", Type: draft.Type, Parameters: draft.Parameters, Inputs: api.BindingInputs{"button": {endpoint("1", 1)}}},
		{ID: "test", Type: draft.Type, Parameters: draft.Parameters, Inputs: api.BindingInputs{"targets": {endpoint("1", 1), endpoint("1", 1)}}},
	} {
		if _, err := m.CreateAutomation(t.Context(), bad); !errors.Is(err, api.ErrInvalidRequest) {
			t.Fatalf("bad draft %+v: %v", bad, err)
		}
	}
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := m.CreateAutomation(t.Context(), draft); err == nil || len(m.instances) != 0 || len(m.byID) != 0 {
		t.Fatalf("published failed save: %v", err)
	}
}

func TestMigrateAndAddUnbound(t *testing.T) {
	dir := t.TempDir()
	files := os.DirFS(dir)
	path := filepath.Join(dir, "automations.yaml")
	legacy := []Config{buttonConfig(), {ID: "unbound", Type: "den-presence"}}
	if err := writeLegacyBindings(t, path, map[string]api.BindingInputs{"test": buttonInputs()}); err != nil {
		t.Fatal(err)
	}
	original, err := fs.ReadFile(files, "automations.yaml")
	if err != nil {
		t.Fatal(err)
	}
	set, err := LoadPrograms(t.Context(), "../../examples", legacy, path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path + ".pre-instances"); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("preview wrote backup")
	}
	if err := set.Migrate(); err != nil {
		t.Fatal(err)
	}
	backup, err := fs.ReadFile(files, "automations.yaml.pre-instances")
	if err != nil || string(backup) != string(original) {
		t.Fatalf("backup: %s %v", backup, err)
	}
	m := emptyManager(t, path)
	newItem, err := m.CreateAutomation(t.Context(), api.AutomationDraft{ID: "third", Type: "button-power", Parameters: map[string]any{"power": "on"}})
	if err != nil || len(newItem.Bindings) != 2 || newItem.Bindings[0].Error != "Unbound" {
		t.Fatalf("unbound: %+v %v", newItem, err)
	}
	for _, config := range [][]Config{nil, legacy} {
		saved, err := LoadPrograms(t.Context(), "../../examples", config, path)
		if err != nil || saved.migrate || len(saved.Programs) != 3 || saved.Programs[2].Info.Revision != newItem.Revision {
			t.Fatalf("restart: %+v %v", saved, err)
		}
		for i, p := range set.Programs {
			if p.Info.Revision != saved.Programs[i].Info.Revision {
				t.Fatalf("legacy instance %d changed", i)
			}
		}
	}
	legacy[0].Name = "changed"
	if _, err := LoadPrograms(t.Context(), "../../examples", legacy, path); err == nil {
		t.Fatal("conflict ignored")
	}
}

func TestInvalidBindingsDocuments(t *testing.T) {
	for _, data := range []string{
		"automations: [{id: same, type: den}, {id: same, type: den}]",
		"automations: [{id: ../bad, type: den}]",
		"automations: [{id: den, type: den, typo: true}]",
		"automations: [{id: den, type: den, inputs: {sensor: null}}]",
		"automations: [{id: den, type: den, inputs: {sensor: [{device: 4, extra: true}]}}]",
		"automations: [{id: den, type: den}]\nunassigned: {den: {}}",
		"automations: []\n---\nautomations: []",
		"den: {sensor: [{device: 4, endpoint: 1}]}",
	} {
		path := filepath.Join(t.TempDir(), "automations.yaml")
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := LoadPrograms(t.Context(), "../../examples", nil, path); err == nil {
			t.Errorf("accepted %q", data)
		}
	}
}

func TestTwoButtonSetup(t *testing.T) {
	path := filepath.Join(t.TempDir(), "automations.yaml")
	m := emptyManager(t, path)
	m.directory = t.TempDir()
	types, err := m.AutomationTypes(t.Context())
	if err != nil || !slices.Contains(types, "bilresa-two-button") {
		t.Fatalf("bundled types: %v %v", types, err)
	}
	draft := api.AutomationDraft{ID: "room", Type: "bilresa-two-button"}
	preview, err := m.PreviewAutomation(t.Context(), draft)
	if err != nil || len(preview.Missing) != 0 || len(preview.Bindings) != 3 {
		t.Fatalf("expected only button and light bindings: %+v %v", preview, err)
	}
	inv := sampleInventoryData(false)
	m.baseline.applyInventory(inv)
	draft.Inputs = api.BindingInputs{
		"on_button": {endpoint("2", 7)}, "off_button": {endpoint("2", 7)}, "targets": {endpoint("1", 1)},
	}
	if _, err := m.CreateAutomation(t.Context(), draft); !errors.Is(err, api.ErrInvalidRequest) {
		t.Fatalf("same button for On and Off: %v", err)
	}
	draft.Inputs["off_button"] = []api.EndpointBinding{endpoint("2", 8)}
	created, err := m.CreateAutomation(t.Context(), draft)
	if err != nil || created.Status != "active" || created.Rules != 4 {
		t.Fatalf("create: %+v %v", created, err)
	}

	set, err := LoadPrograms(t.Context(), m.directory, nil, path)
	if err != nil {
		t.Fatal(err)
	}
	engine := set.Programs[0].Engine
	engine.applyInventory(inv)
	for _, tc := range []struct {
		button uint16
		event  uint32
		want   []Action
	}{
		{7, 3, []Action{{Kind: "power", Value: "on"}}},
		{8, 3, []Action{{Kind: "power", Value: "off"}}},
		{7, 2, []Action{{Kind: "power", Value: "on"}, {Kind: "brightness", Value: int64(100)}, {Kind: "colour_temperature", Value: int64(4000)}}},
		{8, 2, []Action{{Kind: "power", Value: "on"}, {Kind: "brightness", Value: int64(1)}, {Kind: "warmest_colour_temperature"}}},
	} {
		runs, err := engine.Feed(t.Context(), switchEvent(tc.button, tc.event, nil))
		if err != nil || len(runs) != 1 || len(runs[0].Actions) != len(tc.want) {
			t.Fatalf("button %d event %d: %+v %v", tc.button, tc.event, runs, err)
		}
		for i, want := range tc.want {
			want.NodeID, want.Endpoint = "1", 1
			if got := runs[0].Actions[i]; got != want {
				t.Fatalf("button %d event %d: got %+v, want %+v", tc.button, tc.event, got, want)
			}
		}
	}
}
