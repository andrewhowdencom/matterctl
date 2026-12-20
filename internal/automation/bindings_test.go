package automation

import (
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"go.yaml.in/yaml/v3"

	"github.com/andrewhowdencom/matterctl/internal/api"
)

func bindingManager(t *testing.T, path string, c Config) *Manager {
	t.Helper()
	programs, err := LoadPrograms(t.Context(), "../../examples", []Config{c}, path)
	if err != nil {
		t.Fatal(err)
	}
	manager, err := NewManager(t.Context(), programs, &pauseMemory{values: map[string]bool{}}, &historyMemory{}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	inv := sampleInventoryData(false)
	inv.Devices = append(inv.Devices, api.Device{NodeID: "4", Available: true, Endpoints: []api.Endpoint{lightEndpoint(2)}})
	item := manager.instances[0]
	if item.engine == nil {
		t.Fatal(item.info.Error)
	}
	item.engine.applyInventory(inv)
	manager.refresh(item)
	return manager
}

func TestEditBindingsAndRestart(t *testing.T) {
	for _, kind := range []string{"button-power", "bilresa-two-button-lights"} {
		t.Run(kind, func(t *testing.T) {
			c := buttonConfig()
			eventID := uint32(3)
			if kind != "button-power" {
				c.Type = kind
				c.Parameters = map[string]any{"brightness": 100, "kelvin": 4000}
				eventID = 2
			}
			path := filepath.Join(t.TempDir(), "automations.yaml")
			if err := writeLegacyBindings(t, path, map[string]api.BindingInputs{c.ID: buttonInputs(), "other": {"button": {endpoint("2", 9)}}}); err != nil {
				t.Fatal(err)
			}
			m := bindingManager(t, path, c)
			original := m.instances[0].info.Revision
			edit := func(inputs api.BindingInputs) api.Automation {
				t.Helper()
				result, err := m.SetAutomationBindings(t.Context(), c.ID, api.BindingEdit{Revision: m.instances[0].info.Revision, Inputs: inputs})
				if err != nil {
					t.Fatal(err)
				}
				return result
			}
			if _, err := m.SetAutomationPaused(t.Context(), c.ID, true); err != nil {
				t.Fatal(err)
			}
			before, _ := m.ticket(m.instances[0], target{}, target{})
			changed := edit(api.BindingInputs{"button": {{Device: "2", Endpoint: 7}}, "targets": {{Device: "Den Light", Endpoint: 1}, {Device: "4", Endpoint: 2}}})
			after, _ := m.ticket(m.instances[0], target{}, target{})
			if before == after || !changed.Paused || changed.Revision == original || !changed.Bindings[1].Many {
				t.Fatalf("invalid edit %+v", changed)
			}
			m = bindingManager(t, path, c)
			if m.instances[0].info.Revision != changed.Revision {
				t.Fatal("revision changed on restart")
			}
			fire := func(ep uint16) []Firing {
				t.Helper()
				runs, err := m.instances[0].engine.Feed(t.Context(), switchEvent(ep, eventID, nil))
				if err != nil {
					t.Fatal(err)
				}
				return runs
			}
			if len(fire(9)) != 0 {
				t.Fatal("old trigger still works")
			}
			runs := fire(7)
			if len(runs) != 1 || len(runs[0].Actions) < 2 || runs[0].Actions[0].NodeID != "1" || runs[0].Actions[len(runs[0].Actions)-1].NodeID != "4" {
				t.Fatalf("wrong targets %+v", runs)
			}
			edit(api.BindingInputs{"targets": {}})
			m = bindingManager(t, path, c)
			if runs := fire(7); len(runs) != 1 || len(runs[0].Actions) != 0 || m.instances[0].info.Bindings[1].Error != "Unbound" {
				t.Fatalf("empty list after restart %+v", runs)
			}
			cleared := edit(api.BindingInputs{"button": {}})
			if len(fire(7)) != 0 || len(fire(9)) != 0 {
				t.Fatal("unbound source still fires")
			}
			m = bindingManager(t, path, c)
			if m.instances[0].info.Revision != cleared.Revision || len(fire(9)) != 0 || len(fire(7)) != 0 {
				t.Fatal("unbound source reappeared after restart")
			}
			state, _, err := readAutomations(path, nil)
			if err != nil || len(state.Automations) != 1 || state.Unassigned["other"]["button"][0].Endpoint != 9 {
				t.Fatalf("saved bindings: %+v %v", state, err)
			}
			edit(api.BindingInputs{"button": {{Device: "2", Endpoint: 9}}, "targets": {{Device: "1", Endpoint: 1}}})
			if len(fire(9)) != 1 {
				t.Fatal("could not reconnect")
			}
		})
	}
}

func TestBindingEditRejectsInvalidOrStaleChanges(t *testing.T) {
	c := buttonConfig()
	path := filepath.Join(t.TempDir(), "automations.yaml")
	m := bindingManager(t, path, c)
	item := m.instances[0]
	original := item.engine
	rev := item.info.Revision
	for _, inputs := range []api.BindingInputs{
		{"unknown": {}}, {"button": nil}, {"button": {{Device: "2", Endpoint: 7}, {Device: "2", Endpoint: 8}}},
		{"targets": {{Device: "1", Endpoint: 1}, {Device: "Den Light", Endpoint: 1}}},
		{"button": {{Device: "1", Endpoint: 1}}}, {"button": {{Device: "2", Endpoint: 55}}},
		{"targets": {{Device: "5", Endpoint: 1}}}, {"targets": {{Device: "4", Endpoint: 0}}},
		{"button": {{Device: "BILRESA", Endpoint: 7}}},
	} {
		_, err := m.SetAutomationBindings(t.Context(), c.ID, api.BindingEdit{Revision: rev, Inputs: inputs})
		if !errors.Is(err, api.ErrInvalidRequest) {
			t.Fatalf("inputs %+v: %v", inputs, err)
		}
	}
	edit := api.BindingEdit{Revision: "stale", Inputs: api.BindingInputs{"targets": {}}}
	if _, err := m.SetAutomationBindings(t.Context(), c.ID, edit); !errors.Is(err, api.ErrStaleBindings) {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	edit.Revision = rev
	if _, err := m.SetAutomationBindings(t.Context(), c.ID, edit); err == nil || item.engine != original || item.info.Revision != rev {
		t.Fatal("failed save changed the live instance")
	}
	if err := os.WriteFile(filepath.Join(path, "bad"), []byte("["), 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := readAutomations(filepath.Join(path, "bad"), nil); err == nil {
		t.Fatal("malformed state accepted")
	}
}

func TestBindInitiallyEmptyRoles(t *testing.T) {
	c := buttonConfig()

	m := bindingManager(t, filepath.Join(t.TempDir(), "automations.yaml"), c)
	item := m.instances[0]
	if item.info.Bindings[0].Error != "Unbound" || item.info.Bindings[1].Error != "Unbound" {
		t.Fatalf("missing file: %+v", item.info)
	}
	result, err := m.SetAutomationBindings(t.Context(), c.ID, api.BindingEdit{Revision: item.info.Revision, Inputs: api.BindingInputs{"button": {{Device: "2", Endpoint: 7}}, "targets": {{Device: "4", Endpoint: 2}}}})
	if err != nil || result.Status != "active" {
		t.Fatalf("connect: %+v %v", result, err)
	}
}

func writeLegacyBindings(t *testing.T, path string, state map[string]api.BindingInputs) error {
	t.Helper()
	data, err := yaml.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	return os.WriteFile(path, data, 0600)
}

func TestBindOfflineDevices(t *testing.T) {
	path := filepath.Join(t.TempDir(), "automations.yaml")
	m := emptyManager(t, path)
	inv := sampleInventoryData(false)
	inv.Devices[0].Available = false
	inv.Devices[1].Available = false
	m.baseline.applyInventory(inv)
	draft := api.AutomationDraft{
		ID: "lamp", Type: "button-power", Parameters: map[string]any{"power": "on"},
		Inputs: api.BindingInputs{"button": {endpoint("2", 7)}, "targets": {endpoint("1", 1)}},
	}
	created, err := m.CreateAutomation(t.Context(), draft)
	if err != nil || created.Status != "failed" || created.Bindings[0].Error != "Offline" || created.Bindings[1].Error != "Offline" {
		t.Fatalf("create offline: %+v %v", created, err)
	}
	for _, invalid := range []api.BindingInputs{
		{"targets": {endpoint("2", 7)}},
		{"targets": {endpoint("1", 99)}},
		{"button": {endpoint("BILRESA", 9)}},
	} {
		edit := api.BindingEdit{Revision: created.Revision, Inputs: invalid}
		if _, err := m.SetAutomationBindings(t.Context(), draft.ID, edit); !errors.Is(err, api.ErrInvalidRequest) {
			t.Fatalf("invalid offline binding %+v: %v", invalid, err)
		}
	}
	edited, err := m.SetAutomationBindings(t.Context(), draft.ID, api.BindingEdit{
		Revision: created.Revision, Inputs: api.BindingInputs{"button": {endpoint("2", 9)}},
	})
	if err != nil || edited.Bindings[0].Error != "Offline" {
		t.Fatalf("edit offline: %+v %v", edited, err)
	}
	m = emptyManager(t, path)
	item := m.byID[draft.ID]
	inv.Devices[1].Available = true
	item.engine.applyInventory(inv)
	runs, err := item.engine.Feed(t.Context(), switchEvent(9, 3, nil))
	if err != nil || len(runs) != 1 || len(runs[0].Actions) != 0 {
		t.Fatalf("offline target: %+v %v", runs, err)
	}
	inv.Devices[0].Available = true
	item.engine.applyInventory(inv)
	m.refresh(item)
	runs, err = item.engine.Feed(t.Context(), switchEvent(9, 3, nil))
	if err != nil || item.info.Status != "active" || len(runs) != 1 || len(runs[0].Actions) != 1 || runs[0].Actions[0].NodeID != "1" {
		t.Fatalf("reconnected: %+v %v", runs, err)
	}
}
