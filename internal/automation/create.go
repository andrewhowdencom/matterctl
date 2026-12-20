package automation

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"

	"github.com/andrewhowdencom/matterctl/internal/api"
)

// Only expose names that definition can load. Source code stays on the host.
func (m *Manager) AutomationTypes(ctx context.Context) ([]string, error) {
	if m.startupError != "" {
		return nil, api.ErrUnavailable
	}
	names := slices.Sorted(maps.Keys(builtins))
	names = append(names, twoButtonType)
	entries, err := os.ReadDir(m.directory)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	for _, entry := range entries {
		name, ok := strings.CutSuffix(entry.Name(), ".star")
		if ok && entry.Type().IsRegular() && api.ValidAutomationID(name) && builtins[name] == nil && name != twoButtonType {
			names = append(names, name)
		}
	}
	return names, ctx.Err()
}

func draftConfig(d api.AutomationDraft) (Config, error) {
	c := Config{ID: d.ID, Name: strings.TrimSpace(d.Name), Type: d.Type}
	if c.Name == "" {
		c.Name = c.ID
	}
	if len(d.Parameters) != 0 {
		c.Parameters = maps.Clone(d.Parameters)
	}
	for key, value := range c.Parameters {
		switch v := value.(type) {
		case string, bool, int:
		case float64:
			// JSON numbers decode to float64. Preserve integer Starlark
			// arguments both now and when YAML is read after restart.
			if v == float64(int(v)) {
				c.Parameters[key] = int(v)
			}
		default:
			return Config{}, fmt.Errorf("parameter %q must be a scalar", key)
		}
	}
	return c, nil
}

func (m *Manager) prepare(ctx context.Context, d api.AutomationDraft, missing *[]string) (*Engine, error) {
	if m.startupError != "" {
		return nil, api.ErrUnavailable
	}
	c, err := draftConfig(d)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", api.ErrInvalidRequest, err)
	}
	source, err := definition(m.directory, c.Type)
	if err != nil {
		return nil, fmt.Errorf("%w: unavailable automation type %q", api.ErrInvalidRequest, c.Type)
	}
	engine, err := register(ctx, c, d.Inputs, source, missing)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", api.ErrInvalidRequest, err)
	}
	return engine, nil
}

// PreviewAutomation discovers parameters and roles without installing handlers.
func (m *Manager) PreviewAutomation(ctx context.Context, d api.AutomationDraft) (api.AutomationPreview, error) {
	var preview api.AutomationPreview
	d.Inputs = nil
	engine, err := m.prepare(ctx, d, &preview.Missing)
	if len(preview.Missing) != 0 {
		return preview, nil
	}
	if err != nil {
		return preview, err
	}
	preview.Bindings = engine.bindings()
	return preview, nil
}

func (m *Manager) CreateAutomation(ctx context.Context, d api.AutomationDraft) (api.Automation, error) {
	if !api.ValidAutomationID(d.ID) {
		return api.Automation{}, fmt.Errorf("%w: invalid automation ID", api.ErrInvalidRequest)
	}
	if err := validateLists(d.ID, d.Inputs); err != nil {
		return api.Automation{}, fmt.Errorf("%w: %v", api.ErrInvalidRequest, err)
	}
	engine, err := m.prepare(ctx, d, nil)
	if err != nil {
		return api.Automation{}, err
	}
	m.events.Lock()
	defer m.events.Unlock()
	if m.byID[d.ID] != nil || m.state.Unassigned[d.ID] != nil {
		return api.Automation{}, api.ErrAutomationExists
	}
	engine.ready = m.baseline.ready
	engine.devices = maps.Clone(m.baseline.devices)
	engine.occupancy = maps.Clone(m.baseline.occupancy)
	engine.resolve()
	item := &instance{
		info:  api.Automation{ID: d.ID, Name: engine.config.Name, Type: d.Type, Paused: m.startupPauses[d.ID]},
		epoch: map[target]uint64{},
	}
	if err := item.validateSelections(engine, api.BindingEdit{Inputs: d.Inputs}); err != nil {
		return api.Automation{}, err
	}
	item.install(engine)
	state := m.state
	state.Automations = append(slices.Clip(state.Automations), savedAutomation{Config: engine.config, Inputs: d.Inputs})
	if err := ctx.Err(); err != nil {
		return api.Automation{}, err
	}
	if err := writeAutomations(m.automationsPath, state); err != nil {
		return api.Automation{}, fmt.Errorf("save automation: %w", err)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.state = state
	m.instances = append(m.instances, item)
	m.byID[d.ID] = item
	m.recordStatus(item)
	return item.info, nil
}
