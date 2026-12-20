package automation

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/andrewhowdencom/matterctl/internal/api"
	"go.starlark.net/starlark"
	"go.starlark.net/starlarkstruct"
)

type occupancyKey struct {
	node     api.NodeID
	endpoint uint16
}

// Decode projections once for the whole stream. Each instance owns its own
// readiness, pinned references and occupancy baseline, but shares read-only data.
type projection struct {
	inventory  api.Inventory
	Device     api.Device       `json:"device"`
	Ready      bool             `json:"ready"`
	Path       string           `json:"path"`
	State      *api.State       `json:"state"`
	EndpointID uint16           `json:"endpoint_id"`
	ClusterID  uint32           `json:"cluster_id"`
	EventID    uint32           `json:"event_id"`
	Data       map[string]uint8 `json:"data"`
}

func decode(event api.Event) (projection, error) {
	var p projection
	var out any
	switch event.Type {
	case "inventory":
		out = &p.inventory
	case "node_added", "node_updated":
		out = &p.Device
	case "connection", "attribute_updated", "node_event", "endpoint_added", "endpoint_removed":
		out = &p
	default:
		return p, nil
	}
	if err := json.Unmarshal(event.Data, out); err != nil {
		return p, fmt.Errorf("decode %s: %w", event.Type, err)
	}
	return p, nil
}

// Feed consumes one projected event for watch and replay.
func (e *Engine) Feed(ctx context.Context, event api.Event) ([]Firing, error) {
	p, err := decode(event)
	if err != nil {
		return nil, err
	}
	return e.feed(ctx, event, &p)
}

func (e *Engine) feed(ctx context.Context, event api.Event, update *projection) ([]Firing, error) {
	switch event.Type {
	case "inventory":
		e.applyInventory(update.inventory)
		return nil, nil
	case "connection":
		if !update.Ready {
			e.applyInventory(api.Inventory{})
		}
		return nil, nil
	case "node_removed":
		delete(e.devices, event.NodeID)
		e.clearBaseline(event.NodeID)
		e.resolve()
		return nil, nil
	case "node_added", "node_updated", "endpoint_added", "endpoint_removed":
		if update.Device.NodeID != "" {
			e.replaceDevice(update.Device)
			e.resolve()
		}
		return nil, nil
	case "attribute_updated":
		if !e.ready {
			return nil, nil
		}
		if d := update.Device; d.NodeID != "" {
			old := e.devices[d.NodeID]
			if !old.Available || !d.Available {
				e.replaceDevice(d)
			} else {
				e.devices[d.NodeID] = d
			}
			e.resolve()
		}
		if update.State == nil || update.State.Name != "occupancy" {
			return nil, nil
		}
		parts := strings.Split(update.Path, "/")
		if len(parts) != 3 {
			return nil, fmt.Errorf("invalid attribute path %q", update.Path)
		}
		endpoint, err := strconv.ParseUint(parts[0], 10, 16)
		if err != nil {
			return nil, fmt.Errorf("invalid attribute path %q", update.Path)
		}
		var occupied bool
		if err := json.Unmarshal(update.State.Value, &occupied); err != nil {
			return nil, fmt.Errorf("invalid occupancy state: %w", err)
		}
		key := occupancyKey{node: event.NodeID, endpoint: uint16(endpoint)}
		previous, known := e.occupancy[key]
		e.occupancy[key] = occupied
		if !known || previous == occupied {
			return nil, nil
		}
		kind := "occupancy.exit"
		if occupied {
			kind = "occupancy.enter"
		}
		return e.fire(ctx, Signal{Kind: kind, NodeID: event.NodeID, Endpoint: uint16(endpoint), ObservedAt: event.ObservedAt})
	case "node_event":
		if !e.ready {
			return nil, nil
		}
		if update.ClusterID != 59 {
			return nil, nil
		}
		signal := Signal{NodeID: event.NodeID, Endpoint: update.EndpointID, ObservedAt: event.ObservedAt}
		switch update.EventID {
		case 2: // Switch LongPress fires when the hold threshold is reached.
			signal.Kind = "button.long_press"
			return e.fire(ctx, signal)
		case 3: // Switch ShortRelease fires before MultiPressComplete.
			signal.Kind = "button.short_press"
			button, err := e.fire(ctx, signal)
			if err != nil {
				return nil, err
			}
			signal.Kind, signal.Steps = "wheel.step", 1
			wheel, err := e.fire(ctx, signal)
			if err != nil {
				return nil, err
			}
			return append(button, wheel...), nil
		case 6: // Switch MultiPressComplete carries the whole gesture count.
			steps := update.Data["totalNumberOfPressesCounted"]
			if steps == 0 {
				return nil, nil
			}
			signal.Kind, signal.Steps = "wheel.turn", int(steps)
			wheel, err := e.fire(ctx, signal)
			if err != nil {
				return nil, err
			}
			switch steps {
			case 1:
				signal.Kind = "button.single_press"
			case 2:
				signal.Kind = "button.double_press"
			default:
				return wheel, nil
			}
			signal.Steps = 0
			button, err := e.fire(ctx, signal)
			if err != nil {
				return nil, err
			}
			return append(wheel, button...), nil
		default:
			return nil, nil
		}
	default:
		return nil, nil
	}
}

func (e *Engine) applyInventory(inventory api.Inventory) {
	e.ready = inventory.Ready
	e.devices = map[api.NodeID]api.Device{}
	e.occupancy = map[occupancyKey]bool{}
	for _, d := range inventory.Devices {
		e.replaceDevice(d)
	}
	e.resolve()
}

func (e *Engine) clearBaseline(id api.NodeID) {
	for key := range e.occupancy {
		if key.node == id {
			delete(e.occupancy, key)
		}
	}
}

func (e *Engine) replaceDevice(d api.Device) {
	e.devices[d.NodeID] = d
	e.clearBaseline(d.NodeID)
	if !d.Available {
		return
	}
	for _, ep := range d.Endpoints {
		for _, state := range ep.States {
			var occupied bool
			if state.Name == "occupancy" && json.Unmarshal(state.Value, &occupied) == nil {
				e.occupancy[occupancyKey{d.NodeID, ep.ID}] = occupied
			}
		}
	}
}

func (e *Engine) resolve() {
	for _, ref := range e.references {
		ref.problem = e.problem(ref)
	}
}

const offlineProblem = "Offline"

func (e *Engine) problem(ref *deviceRef) string {
	if ref.selector == "" {
		return "Unbound"
	}
	if !e.ready {
		return "Waiting for inventory"
	}
	// Pin a label to its first unambiguous node for the lifetime of this instance.
	if ref.resolved == "" {
		id, err := resolveDevice(ref.selector, e.devices)
		if err != nil {
			return err.Error()
		}
		ref.resolved = id
	}
	d, ok := e.devices[ref.resolved]
	if !ok {
		return "Node missing"
	}
	ref.label = d.Label
	for _, ep := range d.Endpoints {
		if ep.ID != ref.endpoint {
			continue
		}
		for _, capability := range ref.capabilities {
			if !supports(ep, capability) {
				return "Missing capability " + capability
			}
		}
		// Only compatible endpoints may be saved while offline.
		if !d.Available {
			return offlineProblem
		}
		ref.power = ep.Power
		return ""
	}
	return "Endpoint missing"
}

func supports(ep api.Endpoint, capability string) bool {
	switch capability {
	case "switch", "occupancy":
		return slices.ContainsFunc(ep.ServerClusters, func(c api.Cluster) bool {
			return capability == "switch" && c.ID == 59 || capability == "occupancy" && c.ID == 1030
		})
	default:
		return slices.Contains(ep.Capabilities, capability)
	}
}

func (r *deviceRef) binding() api.Binding {
	return api.Binding{
		Many: r.many, Role: r.role, Device: r.selector, NodeID: r.resolved, Label: r.label, Endpoint: r.endpoint,
		Capabilities: r.capabilities, Source: r.source, Error: r.problem,
	}
}

func (e *Engine) bindings() []api.Binding {
	result := make([]api.Binding, 0, len(e.references))
	for _, r := range e.references {
		result = append(result, r.binding())
	}
	return result
}

func resolveDevice(selector string, devices map[api.NodeID]api.Device) (api.NodeID, error) {
	if number, err := strconv.ParseUint(selector, 10, 64); err == nil {
		id := api.NodeID(strconv.FormatUint(number, 10))
		if _, ok := devices[id]; ok {
			return id, nil
		}
		return "", fmt.Errorf("node %s is absent from inventory", id)
	}
	var found api.NodeID
	for id, device := range devices {
		if device.Label != selector {
			continue
		}
		if found != "" {
			return "", fmt.Errorf("device label %q is ambiguous", selector)
		}
		found = id
	}
	if found == "" {
		return "", fmt.Errorf("device label %q is absent from inventory", selector)
	}
	return found, nil
}

func (r *deviceRef) matches(s Signal) bool {
	return r != nil && r.problem == "" && r.resolved == s.NodeID && r.endpoint == s.Endpoint
}

func (e *Engine) fire(ctx context.Context, signal Signal) ([]Firing, error) {
	var firings []Firing
	for index, rule := range e.rules {
		t := rule.trigger
		if t.kind != signal.Kind {
			continue
		}
		event := signal
		if t.down.matches(event) {
			event.Steps = -event.Steps
		} else if !t.device.matches(event) {
			continue
		}
		plan, err := rule.handler(ctx, event)
		if err != nil {
			return nil, fmt.Errorf("rule %d: %w", index+1, err)
		}
		firing := Firing{Rule: index + 1, Signal: event, Actions: []Action{}}
		skipped := map[*deviceRef]bool{}
		for _, a := range plan {
			if a.device.problem != "" {
				if !skipped[a.device] {
					firing.Skipped = append(firing.Skipped, a.device.binding())
					skipped[a.device] = true
				}
				continue
			}
			firing.Actions = append(firing.Actions, Action{Kind: a.kind, NodeID: a.device.resolved, Endpoint: a.device.endpoint, Value: a.value})
		}
		firings = append(firings, firing)
	}
	return firings, nil
}

func plan(ctx context.Context, handler starlark.Callable, signal Signal) ([]*actionValue, error) {
	thread := &starlark.Thread{Name: "automation handler"}
	thread.SetMaxExecutionSteps(10_000)
	stop := context.AfterFunc(ctx, func() { thread.Cancel("handler canceled") })
	defer stop()
	value := starlarkstruct.FromStringDict(starlark.String("event"), starlark.StringDict{
		"kind": starlark.String(signal.Kind), "node_id": starlark.String(signal.NodeID),
		"endpoint": starlark.MakeInt(int(signal.Endpoint)), "steps": starlark.MakeInt(signal.Steps),
	})
	result, err := starlark.Call(thread, handler, starlark.Tuple{value}, nil)
	if err != nil {
		return nil, fmt.Errorf("evaluate handler: %w", err)
	}
	var values []starlark.Value
	switch items := result.(type) {
	case *starlark.List:
		for item := range items.Elements() {
			values = append(values, item)
		}
	case starlark.Tuple:
		values = items
	default:
		return nil, fmt.Errorf("handler must return a list or tuple of actions")
	}
	if len(values) > 32 {
		return nil, fmt.Errorf("handler returned more than 32 actions")
	}
	actions := make([]*actionValue, 0, len(values))
	for _, value := range values {
		planned, ok := value.(*actionValue)
		if !ok {
			return nil, fmt.Errorf("handler returned %s instead of an action", value.Type())
		}
		actions = append(actions, planned)
	}
	return actions, nil
}
