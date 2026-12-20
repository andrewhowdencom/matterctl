package automation

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"

	"github.com/andrewhowdencom/matterctl/internal/api"
	"go.yaml.in/yaml/v3"
)

type savedAutomation struct {
	Config `yaml:",inline"`
	Inputs api.BindingInputs `yaml:"inputs,omitempty"`
}

type automationFile struct {
	Automations []savedAutomation `yaml:"automations"`
	// Keep assignments left behind by removed legacy instances inert.
	Unassigned map[string]api.BindingInputs `yaml:"unassigned,omitempty"`
}

func decodeAutomations(data []byte, out any) error {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(out); err != nil {
		return err
	}
	if dec.Decode(new(any)) != io.EOF {
		return errors.New("expected one automations document")
	}
	return nil
}

func readAutomations(path string, legacy []Config) (automationFile, bool, error) {
	// #nosec G304 -- path set by the operator at startup.
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		data = []byte("{}")
	} else if err != nil {
		return automationFile{}, false, err
	}
	var state automationFile
	err = decodeAutomations(data, &state)
	migrate := false
	if err != nil || state.Automations == nil {
		var old map[string]api.BindingInputs
		if oldErr := decodeAutomations(data, &old); oldErr != nil || old == nil {
			if err == nil {
				err = errors.New("expected an automations list")
			}
			return automationFile{}, false, err
		}
		if len(legacy) == 0 && len(old) != 0 {
			return automationFile{}, false, errors.New("legacy bindings require the original config.yaml for migration")
		}
		state = automationFile{Unassigned: old}
		for _, c := range legacy {
			if inputs, ok := old[c.ID]; ok && inputs == nil {
				return automationFile{}, false, fmt.Errorf("invalid saved bindings for %q", c.ID)
			}
			state.Automations = append(state.Automations, savedAutomation{Config: c, Inputs: old[c.ID]})
			delete(old, c.ID)
		}
		migrate = len(legacy) > 0
	} else {
		// The installed config is read-only. Allow it to remain mounted across
		// upgrades, but never silently overwrite changes in either file.
		current := make(map[string]Config, len(state.Automations))
		for _, a := range state.Automations {
			current[a.ID] = a.Config
		}
		for _, c := range legacy {
			saved, ok := current[c.ID]
			if !ok || saved.Name != c.Name || saved.Type != c.Type ||
				!maps.EqualFunc(saved.Parameters, c.Parameters, reflect.DeepEqual) {
				return automationFile{}, false, fmt.Errorf("conflicting automation %q: move changes to automations.yaml and remove automations from config.yaml", c.ID)
			}
		}
	}
	for id, inputs := range state.Unassigned {
		if !api.ValidAutomationID(id) || inputs == nil {
			return automationFile{}, false, fmt.Errorf("invalid unassigned bindings for %q", id)
		}
		if err := validateLists(id, inputs); err != nil {
			return automationFile{}, false, err
		}
	}
	for _, a := range state.Automations {
		if _, ok := state.Unassigned[a.ID]; ok {
			return automationFile{}, false, fmt.Errorf("automation %q also has unassigned bindings", a.ID)
		}
		if err := validateLists(a.ID, a.Inputs); err != nil {
			return automationFile{}, false, err
		}
	}
	return state, migrate, nil
}

func validateLists(id string, inputs api.BindingInputs) error {
	for role, entries := range inputs {
		if entries == nil {
			return fmt.Errorf("bindings for %s.%s must be a list", id, role)
		}
	}
	return nil
}

// Migrate saves the joined legacy files only when serving. Check, watch and
// replay must be safe to run against read-only mounts.
func (set *ProgramSet) Migrate() error {
	if !set.migrate {
		return nil
	}
	backup := set.path + ".pre-instances"
	if err := os.Link(set.path, backup); err != nil && !errors.Is(err, os.ErrNotExist) {
		// A previous attempt may have made the backup but failed to save.
		src, srcErr := os.Stat(set.path)
		dst, dstErr := os.Stat(backup)
		if srcErr != nil || dstErr != nil || !os.SameFile(src, dst) {
			return fmt.Errorf("back up legacy bindings: %w", err)
		}
	}
	if err := writeAutomations(set.path, set.state); err != nil {
		return fmt.Errorf("migrate automations: %w", err)
	}
	set.migrate = false
	return nil
}

func writeAutomations(path string, state automationFile) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	data, err := yaml.Marshal(state)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".automations-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(f.Name()) }()
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

// Re-register closures that captured individual endpoints or tuples. Keep the
// current stream baseline and label pins so editing never synthesizes an event.
func (item *instance) rebind(ctx context.Context, inputs api.BindingInputs) (*Engine, error) {
	old := item.engine
	next, err := instantiate(ctx, old.config, inputs, old.source)
	if err != nil {
		return nil, err
	}
	next.ready, next.devices, next.occupancy = old.ready, old.devices, old.occupancy
	for _, ref := range next.references {
		for _, prev := range old.references {
			if prev.role == ref.role && prev.selector == ref.selector && prev.endpoint == ref.endpoint {
				ref.resolved, ref.label = prev.resolved, prev.label
				break
			}
		}
	}
	next.resolve()
	return next, nil
}

func (item *instance) install(next *Engine) {
	item.engine = next
	item.pauseEpoch++ // Invalidate queued work from the previous registration.
	item.info.Revision = next.revision
	item.info.Rules = next.RuleCount()
	item.info.Bindings = next.bindings()
	item.info.Status = instanceStatus(item.info)
}

func (item *instance) editedInputs(edit api.BindingEdit) (api.BindingInputs, error) {
	if len(edit.Inputs) == 0 || edit.Revision == "" {
		return nil, api.ErrInvalidRequest
	}
	if edit.Revision != item.info.Revision {
		return nil, api.ErrStaleBindings
	}
	inputs := api.BindingInputs{}
	maps.Copy(inputs, item.engine.inputs)
	for role, entries := range edit.Inputs {
		if !item.engine.usedInputs[role] {
			return nil, fmt.Errorf("%w: unknown role %q", api.ErrInvalidRequest, role)
		}
		if entries == nil {
			return nil, api.ErrInvalidRequest
		}
		if len(entries) == 0 {
			delete(inputs, role)
			continue
		}
		inputs[role] = slices.Clone(entries)
	}
	return inputs, nil
}

// Keep existing selectors, including missing nodes. New selections must
// identify compatible endpoints in the current inventory by node ID.
func (item *instance) validateSelections(next *Engine, edit api.BindingEdit) error {
	if next.config.Type == twoButtonType {
		on, off := next.inputs["on_button"], next.inputs["off_button"]
		if len(on) == 1 && len(off) == 1 && on[0] == off[0] {
			return fmt.Errorf("%w: choose different buttons for On and Off", api.ErrInvalidRequest)
		}
	}
	type selection struct {
		role, device string
		endpoint     uint16
	}
	seen := map[selection]bool{}
	for _, ref := range next.references {
		if edit.Inputs[ref.role] == nil || ref.selector == "" {
			continue
		}
		device := ref.selector
		if ref.resolved != "" {
			device = string(ref.resolved)
		}
		key := selection{ref.role, device, ref.endpoint}
		if seen[key] {
			return fmt.Errorf("%w: duplicate endpoint for %s", api.ErrInvalidRequest, ref.role)
		}
		seen[key] = true
		if ref.selector == string(ref.resolved) && (ref.problem == "" || ref.problem == offlineProblem) {
			continue
		}
		if !slices.ContainsFunc(item.info.Bindings, func(b api.Binding) bool {
			return b.Role == ref.role && b.Device == ref.selector && b.Endpoint == ref.endpoint
		}) {
			return fmt.Errorf("%w: select a compatible endpoint for %s", api.ErrInvalidRequest, ref.role)
		}
	}
	return nil
}

func (m *Manager) SetAutomationBindings(ctx context.Context, id string, edit api.BindingEdit) (api.Automation, error) {
	m.events.Lock()
	defer m.events.Unlock()
	if m.startupError != "" {
		return api.Automation{}, api.ErrUnavailable
	}
	item, ok := m.byID[id]
	if !ok {
		return api.Automation{}, api.ErrNotFound
	}
	if item.engine == nil {
		return api.Automation{}, api.ErrUnavailable
	}
	inputs, err := item.editedInputs(edit)
	if err != nil {
		return api.Automation{}, err
	}
	next, err := item.rebind(ctx, inputs)
	if err != nil {
		return api.Automation{}, fmt.Errorf("%w: %v", api.ErrInvalidRequest, err)
	}
	if err := item.validateSelections(next, edit); err != nil {
		return api.Automation{}, err
	}
	state := m.state
	state.Automations = slices.Clone(state.Automations)
	for i, a := range state.Automations {
		if a.ID == id {
			state.Automations[i].Inputs = inputs
			break
		}
	}
	if err := ctx.Err(); err != nil {
		return api.Automation{}, err
	}
	if err := writeAutomations(m.automationsPath, state); err != nil {
		return api.Automation{}, fmt.Errorf("save bindings: %w", err)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.state = state
	item.install(next)
	m.record(api.HistoryEntry{Kind: "automation.bindings", Summary: item.info.Name + " bindings updated", File: id, Revision: item.info.Revision, Outcome: item.info.Status, Details: mustActionJSON(item.info.Bindings)})
	return item.info, nil
}
