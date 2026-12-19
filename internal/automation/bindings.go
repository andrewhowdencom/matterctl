package automation

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"

	"github.com/andrewhowdencom/matterctl/internal/api"
	"go.yaml.in/yaml/v3"
)

func readBindings(path string) (map[string]api.BindingInputs, error) {
	// #nosec G304 -- path set by the operator at startup.
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return map[string]api.BindingInputs{}, nil
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	var state map[string]api.BindingInputs
	dec := yaml.NewDecoder(f)
	dec.KnownFields(true)
	if err := dec.Decode(&state); err != nil {
		return nil, err
	}
	if state == nil || dec.Decode(new(any)) != io.EOF {
		return nil, errors.New("expected one bindings map")
	}
	for id, inputs := range state {
		if !api.ValidAutomationID(id) || inputs == nil {
			return nil, fmt.Errorf("invalid saved bindings for %q", id)
		}
		for role, entries := range inputs {
			if entries == nil {
				return nil, fmt.Errorf("bindings for %s.%s must be a list", id, role)
			}
		}
	}
	return state, nil
}

func writeBindings(path string, state map[string]api.BindingInputs) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	data, err := yaml.Marshal(state)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".bindings-*")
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

// Existing offline selectors can stay in a collection. New selections must
// identify compatible endpoints in the current inventory by node ID.
func (item *instance) validateSelections(next *Engine, edit api.BindingEdit) error {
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
		if ref.selector == string(ref.resolved) && ref.problem == "" {
			continue
		}
		if !slices.ContainsFunc(item.info.Bindings, func(b api.Binding) bool {
			return b.Role == ref.role && b.Device == ref.selector && b.Endpoint == ref.endpoint
		}) {
			return fmt.Errorf("%w: select an available, compatible endpoint for %s", api.ErrInvalidRequest, ref.role)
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
	state := maps.Clone(m.bindings)
	if len(inputs) == 0 {
		delete(state, id)
	} else {
		state[id] = inputs
	}
	if err := ctx.Err(); err != nil {
		return api.Automation{}, err
	}
	if err := writeBindings(m.bindingsPath, state); err != nil {
		return api.Automation{}, fmt.Errorf("save bindings: %w", err)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.bindings = state
	item.install(next)
	m.record(api.HistoryEntry{Kind: "automation.bindings", Summary: item.info.Name + " bindings updated", File: id, Revision: item.info.Revision, Outcome: item.info.Status, Details: mustActionJSON(item.info.Bindings)})
	return item.info, nil
}
