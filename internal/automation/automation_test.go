package automation

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/andrewhowdencom/matterctl/internal/api"
)

func endpoint(device string, id uint16) api.EndpointBinding {
	return api.EndpointBinding{Device: device, Endpoint: id}
}

func buttonConfig() Config {
	return Config{ID: "test", Type: "button-power", Parameters: map[string]any{"power": "on"}}
}

func buttonInputs() api.BindingInputs {
	return api.BindingInputs{"button": {endpoint("2", 9)}, "targets": {endpoint("Den Light", 1)}}
}

func example(t *testing.T, c Config, inputs api.BindingInputs) *Engine {
	t.Helper()
	source, err := definition("../../examples", c.Type)
	if err != nil {
		t.Fatal(err)
	}
	e, err := instantiate(t.Context(), c, inputs, source)
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func TestTwoButtonRoomBindings(t *testing.T) {
	for _, test := range []struct {
		name     string
		node     api.NodeID
		endpoint uint16
		eventID  uint32
		target   api.NodeID
		kinds    []string
		values   []any
	}{
		{"on click", "2", 1, 3, "1", []string{"power"}, []any{"on"}},
		{"off click", "2", 2, 3, "1", []string{"power"}, []any{"off"}},
		{"on hold", "2", 1, 2, "1", []string{"power", "brightness", "colour_temperature"}, []any{"on", int64(100), int64(4000)}},
		{"off hold", "2", 2, 2, "1", []string{"power", "brightness", "warmest_colour_temperature"}, []any{"on", int64(1), nil}},
	} {
		t.Run(test.name, func(t *testing.T) {
			c := buttonConfig()
			inputs := buttonInputs()
			inputs["button"] = []api.EndpointBinding{endpoint("2", test.endpoint)}
			if test.eventID == 2 {
				c.Type = "bilresa-two-button-lights"
				temperature := any("warmest")
				if test.endpoint == 1 {
					temperature = 4000
				}
				c.Parameters = map[string]any{"brightness": int(test.values[1].(int64)), "kelvin": temperature}
			} else {
				c.Parameters["power"] = test.values[0]
			}
			engine := example(t, c, inputs)
			inv := sampleInventoryData(false)
			inv.Devices[1].Endpoints = []api.Endpoint{buttonEndpoint(test.endpoint)}
			engine.applyInventory(inv)
			event := sampleEvent("node_event", test.node, struct {
				EndpointID uint16 `json:"endpoint_id"`
				ClusterID  uint32 `json:"cluster_id"`
				EventID    uint32 `json:"event_id"`
			}{test.endpoint, 59, test.eventID})
			firings, err := engine.Feed(t.Context(), event)
			if err != nil {
				t.Fatal(err)
			}
			if len(firings) != 1 || len(firings[0].Actions) != len(test.kinds) {
				t.Fatalf("firings = %+v", firings)
			}
			for i, action := range firings[0].Actions {
				if action.Kind != test.kinds[i] || action.Value != test.values[i] || action.NodeID != test.target {
					t.Fatalf("action %d = %+v", i, action)
				}
			}
		})
	}
}
func buttonEndpoint(id uint16) api.Endpoint {
	return api.Endpoint{ID: id, ServerClusters: []api.Cluster{{ID: 59}}}
}
func lightEndpoint(id uint16) api.Endpoint {
	return api.Endpoint{ID: id, Capabilities: []string{"power.on", "power.off", "power.toggle", "brightness.set", "color.temperature", "color.hue_saturation"}}
}
func TestScrollWheelRoomBindings(t *testing.T) {
	c := Config{ID: "wheel", Type: "bilresa-scroll-wheel-lights"}
	inputs := api.BindingInputs{"targets": {endpoint("31", 1), endpoint("32", 2)}}
	remote := api.Device{NodeID: "30", Available: true}
	for i, group := range []string{"colour", "temperature", "brightness"} {
		for j, key := range []string{"up", "down", "button"} {
			ep := 10 + i*3 + j
			inputs[group+"_"+key] = []api.EndpointBinding{endpoint("30", uint16(ep))}
			remote.Endpoints = append(remote.Endpoints, buttonEndpoint(uint16(ep)))
		}
	}
	engine := example(t, c, inputs)
	if engine.RuleCount() != 12 {
		t.Fatal(engine.RuleCount())
	}
	engine.applyInventory(api.Inventory{Ready: true, Devices: []api.Device{remote, {NodeID: "31", Available: true, Endpoints: []api.Endpoint{lightEndpoint(1)}}, {NodeID: "32", Available: true, Endpoints: []api.Endpoint{lightEndpoint(2)}}}})
	for _, test := range []struct {
		name     string
		node     api.NodeID
		endpoint uint16
		eventID  uint32
		count    uint8
		kinds    []string
		values   []any
		targets  []api.NodeID
	}{
		{"colour up", "30", 10, 3, 0, []string{"adjust_colour"}, []any{int64(12)}, []api.NodeID{"31", "32"}},
		{"colour down", "30", 11, 3, 0, []string{"adjust_colour"}, []any{int64(-12)}, []api.NodeID{"31", "32"}},
		{"temperature up", "30", 13, 3, 0, []string{"adjust_colour_temperature"}, []any{int64(150)}, []api.NodeID{"31", "32"}},
		{"temperature down", "30", 14, 3, 0, []string{"adjust_colour_temperature"}, []any{int64(-150)}, []api.NodeID{"31", "32"}},
		{"brightness up", "30", 16, 3, 0, []string{"adjust_brightness"}, []any{int64(5)}, []api.NodeID{"31", "32"}},
		{"brightness down", "30", 17, 3, 0, []string{"adjust_brightness"}, []any{int64(-5)}, []api.NodeID{"31", "32"}},
		{"single colour", "30", 12, 6, 1, []string{"toggle"}, []any{nil}, []api.NodeID{"31", "32"}},
		{"single temperature", "30", 15, 6, 1, []string{"toggle"}, []any{nil}, []api.NodeID{"31", "32"}},
		{"single brightness", "30", 18, 6, 1, []string{"toggle"}, []any{nil}, []api.NodeID{"31", "32"}},
		{"double colour", "30", 12, 6, 2, []string{"power", "brightness", "warmest_colour_temperature"}, []any{"on", int64(1), nil}, []api.NodeID{"31", "32"}},
		{"double temperature", "30", 15, 6, 2, []string{"power", "brightness", "warmest_colour_temperature"}, []any{"on", int64(1), nil}, []api.NodeID{"31", "32"}},
		{"double brightness", "30", 18, 6, 2, []string{"power", "brightness", "warmest_colour_temperature"}, []any{"on", int64(1), nil}, []api.NodeID{"31", "32"}},
		{"long colour", "30", 12, 2, 0, []string{"power", "brightness", "colour_temperature"}, []any{"on", int64(100), int64(4000)}, []api.NodeID{"31", "32"}},
		{"long temperature", "30", 15, 2, 0, []string{"power", "brightness", "colour_temperature"}, []any{"on", int64(100), int64(4000)}, []api.NodeID{"31", "32"}},
		{"long brightness", "30", 18, 2, 0, []string{"power", "brightness", "colour_temperature"}, []any{"on", int64(100), int64(4000)}, []api.NodeID{"31", "32"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			firings, err := engine.Feed(t.Context(), sampleEvent("node_event", test.node, struct {
				EndpointID uint16           `json:"endpoint_id"`
				ClusterID  uint32           `json:"cluster_id"`
				EventID    uint32           `json:"event_id"`
				Data       map[string]uint8 `json:"data,omitempty"`
			}{test.endpoint, 59, test.eventID, map[string]uint8{"totalNumberOfPressesCounted": test.count}}))
			if err != nil {
				t.Fatal(err)
			}
			if len(firings) != 1 || len(firings[0].Actions) != len(test.targets)*len(test.kinds) {
				t.Fatalf("firings = %+v", firings)
			}
			for i, target := range test.targets {
				for j, kind := range test.kinds {
					action := firings[0].Actions[i*len(test.kinds)+j]
					if action.NodeID != target || action.Kind != kind || action.Value != test.values[j] {
						t.Fatalf("target %d action %d = %+v", i, j, action)
					}
				}
			}
		})
	}
	for _, endpoint := range []uint16{12, 15, 18} {
		firings, err := engine.Feed(t.Context(), sampleEvent("node_event", "30", struct {
			EndpointID uint16 `json:"endpoint_id"`
			ClusterID  uint32 `json:"cluster_id"`
			EventID    uint32 `json:"event_id"`
		}{endpoint, 59, 3}))
		if err != nil || len(firings) != 0 {
			t.Fatalf("short release on endpoint %d fired %+v: %v", endpoint, firings, err)
		}
	}
}

const exampleRules = `
den=input("light","power.on")
presence=input("sensor","occupancy")
button=input("button","switch")
up=input("up","switch")
down=input("down","switch")
def daytime(event):
    return [power(den, "on"), brightness(den, 90), colour_temperature(den, 5000)]
on(occupied(presence), daytime)
on(wheel(up, down), lambda event: [adjust_brightness(den, event.steps * 5)])
on(short_release(button), lambda event: [toggle(den)])
`

func testRules(t *testing.T, source string) *Engine {
	t.Helper()
	inputs := api.BindingInputs{"light": {endpoint("Den Light", 1)}, "button": {endpoint("2", 9)}, "up": {endpoint("2", 7)}, "down": {endpoint("2", 8)}}
	if strings.Contains(source, "sensor") {
		inputs["sensor"] = []api.EndpointBinding{endpoint("3", 1)}
	}
	engine, err := instantiate(t.Context(), Config{Type: "test"}, inputs, []byte(source))
	if err != nil {
		t.Fatal(err)
	}
	return engine
}

func TestRulesPreviewPresenceWheelAndButton(t *testing.T) {
	engine := testRules(t, exampleRules)
	if engine.RuleCount() != 3 {
		t.Fatalf("rule count = %d, want 3", engine.RuleCount())
	}
	apply := func(event api.Event) []Firing {
		t.Helper()
		fired, err := engine.Feed(t.Context(), event)
		if err != nil {
			t.Fatal(err)
		}
		return fired
	}
	if got := apply(sampleInventory(false)); len(got) != 0 {
		t.Fatalf("initial snapshot fired %v", got)
	}
	if got := apply(occupancyUpdate(true)); len(got) != 1 || got[0].Rule != 1 || len(got[0].Actions) != 3 || got[0].Actions[0].Kind != "power" || got[0].Actions[1].Value != int64(90) || got[0].Actions[2].Value != int64(5000) {
		t.Fatalf("presence plan = %+v", got)
	}
	if got := apply(occupancyUpdate(true)); len(got) != 0 {
		t.Fatalf("unchanged occupancy fired %v", got)
	}
	if got := apply(switchEvent(7, 1, nil)); len(got) != 0 {
		t.Fatalf("initial press fired %v", got)
	}
	if got := apply(switchEvent(7, 6, map[string]uint8{"totalNumberOfPressesCounted": 3})); len(got) != 1 || got[0].Signal.Steps != 3 || got[0].Actions[0].Value != int64(15) {
		t.Fatalf("up wheel plan = %+v", got)
	}
	if got := apply(switchEvent(8, 6, map[string]uint8{"totalNumberOfPressesCounted": 2})); len(got) != 1 || got[0].Signal.Steps != -2 || got[0].Actions[0].Value != int64(-10) {
		t.Fatalf("down wheel plan = %+v", got)
	}
	if got := apply(switchEvent(9, 3, nil)); len(got) != 1 || got[0].Rule != 3 || got[0].Actions[0].Kind != "toggle" {
		t.Fatalf("button plan = %+v", got)
	}
	apply(occupancyUpdate(false))
	if got := apply(occupancyUpdate(true)); len(got) != 1 {
		t.Fatalf("second occupancy transition = %+v", got)
	}
	if got := apply(sampleInventory(true)); len(got) != 0 {
		t.Fatalf("reconnect snapshot fired %v", got)
	}
	if got := apply(occupancyUpdate(true)); len(got) != 0 {
		t.Fatalf("report equal to reconnect baseline fired %v", got)
	}
}

func TestDenPresenceOnOffEdges(t *testing.T) {
	engine := example(t, Config{ID: "presence", Type: "den-presence"}, api.BindingInputs{"sensor": {endpoint("Den Presence Sensor", 1)}, "targets": {endpoint("1", 1)}})
	if engine.RuleCount() != 2 {
		t.Fatalf("registered %d rules, want 2", engine.RuleCount())
	}
	inventory := sampleInventoryData(true)
	inventory.Devices[2].Label = "Den Presence Sensor"
	if firings, err := engine.Feed(t.Context(), sampleEvent("inventory", "", inventory)); err != nil || len(firings) != 0 {
		t.Fatalf("initial occupied inventory fired %v, error %v", firings, err)
	}
	for _, test := range []struct {
		occupied bool
		kind     string
		power    string
	}{
		{true, "", ""},
		{false, "occupancy.exit", "off"},
		{false, "", ""},
		{true, "occupancy.enter", "on"},
		{true, "", ""},
	} {
		firings, err := engine.Feed(t.Context(), occupancyUpdate(test.occupied))
		if err != nil {
			t.Fatal(err)
		}
		if test.kind == "" {
			if len(firings) != 0 {
				t.Fatalf("unchanged occupancy fired %+v", firings)
			}
			continue
		}
		if len(firings) != 1 || firings[0].Signal.Kind != test.kind || len(firings[0].Actions) != 1 || firings[0].Actions[0].Kind != "power" || firings[0].Actions[0].NodeID != "1" || firings[0].Actions[0].Endpoint != 1 || firings[0].Actions[0].Value != test.power {
			t.Fatalf("occupancy=%v fired %+v, want %s power %s", test.occupied, firings, test.kind, test.power)
		}
	}
}

func TestSwitchPrimitivesSeparateImmediateReleaseFromCompletedGesture(t *testing.T) {
	engine := testRules(t, `
light=input("light","power.on")
button=input("button","switch")
up=input("up","switch")
down=input("down","switch")
on(short_release(button), lambda event: [toggle(light)])
on(single_press(button), lambda event: [power(light, "on")])
on(double_press(button), lambda event: [power(light, "off")])
on(long_press(button), lambda event: [brightness(light, 50)])
on(wheel_step(up,down),
   lambda event: [adjust_brightness(light, event.steps * 5)])
`)
	if _, err := engine.Feed(t.Context(), sampleInventory(false)); err != nil {
		t.Fatal(err)
	}
	check := func(endpoint uint16, eventID uint32, fields map[string]uint8, wantRule int, wantValue any) {
		t.Helper()
		firings, err := engine.Feed(t.Context(), switchEvent(endpoint, eventID, fields))
		if err != nil {
			t.Fatal(err)
		}
		if wantRule == 0 {
			if len(firings) != 0 {
				t.Fatalf("event %d on endpoint %d unexpectedly fired %+v", eventID, endpoint, firings)
			}
			return
		}
		if len(firings) != 1 || firings[0].Rule != wantRule || len(firings[0].Actions) != 1 || firings[0].Actions[0].Value != wantValue {
			t.Fatalf("event %d on endpoint %d fired %+v, want rule %d value %v", eventID, endpoint, firings, wantRule, wantValue)
		}
	}
	check(9, 1, nil, 0, nil) // InitialPress does not decide a gesture.
	check(9, 3, nil, 1, nil) // ShortRelease toggles before the final count.
	check(9, 6, map[string]uint8{"totalNumberOfPressesCounted": 1}, 2, "on")
	check(9, 6, map[string]uint8{"totalNumberOfPressesCounted": 2}, 3, "off")
	check(9, 2, nil, 4, int64(50))
	check(9, 4, nil, 0, nil) // LongRelease does not also toggle.
	check(7, 3, nil, 5, int64(5))
	check(8, 3, nil, 5, int64(-5))
	check(7, 6, map[string]uint8{"totalNumberOfPressesCounted": 4}, 0, nil)
}

func TestRuleValidation(t *testing.T) {
	for _, source := range []string{`device("Den Light")`, `on(1, lambda e: [])`, `x=1`, `input("no_such_input","switch")`} {
		if _, err := instantiate(t.Context(), Config{Type: "test"}, nil, []byte(source)); err == nil {
			t.Errorf("accepted %s", source)
		}
	}
	engine := testRules(t, strings.Replace(exampleRules, "toggle(den)", "brightness(den,120)", 1))
	engine.applyInventory(sampleInventoryData(false))
	if _, err := engine.Feed(t.Context(), switchEvent(9, 3, nil)); err == nil || !strings.Contains(err.Error(), "brightness must") {
		t.Fatal(err)
	}
}

func TestBindingIsolationAndRecovery(t *testing.T) {
	c := buttonConfig()
	inputs := buttonInputs()
	inputs["targets"] = []api.EndpointBinding{endpoint("Den Light", 1), endpoint("4", 1)}
	e := example(t, c, inputs)
	inv := sampleInventoryData(false)
	e.applyInventory(inv)
	check := func(status string, want string) {
		t.Helper()
		if got := instanceStatus(api.Automation{Bindings: e.bindings()}); got != status {
			t.Fatalf("status %s want %s: %+v", got, status, e.bindings())
		}
		f, err := e.Feed(t.Context(), switchEvent(9, 3, nil))
		if err != nil {
			t.Fatal(err)
		}
		var ids []api.NodeID
		for _, fire := range f {
			for _, action := range fire.Actions {
				ids = append(ids, action.NodeID)
			}
		}
		if fmt.Sprint(ids) != want {
			t.Fatalf("got %v want %s", ids, want)
		}
	}
	feed := func(event api.Event) {
		t.Helper()
		if f, err := e.Feed(t.Context(), event); err != nil || len(f) > 0 {
			t.Fatalf("unexpected replay %+v %v", f, err)
		}
	}
	check("degraded", "[1]")
	other := api.Device{NodeID: "4", Available: true, Endpoints: []api.Endpoint{lightEndpoint(1)}}
	feed(sampleEvent("node_added", "4", other))
	check("active", "[1 4]")
	other.Available = false
	feed(sampleEvent("node_updated", "4", other))
	check("degraded", "[1]")
	other.Available = true
	feed(sampleEvent("node_updated", "4", other))
	check("active", "[1 4]")
	feed(sampleEvent("node_removed", "1", nil))
	other.Label = "Den Light"
	feed(sampleEvent("node_updated", "4", other))
	check("degraded", "[4]")
	feed(sampleEvent("node_removed", "2", nil))
	check("failed", "[]")
	feed(sampleEvent("node_added", "2", inv.Devices[1]))
	check("degraded", "[4]")
	feed(sampleEvent("node_added", "1", inv.Devices[0]))
	check("active", "[1 4]")
	inv.Devices = append(inv.Devices, other)
	e = example(t, c, inputs)
	e.applyInventory(inv)
	check("degraded", "[4]")
	if !strings.Contains(e.bindings()[1].Error, "ambiguous") {
		t.Fatal(e.bindings())
	}
}

func sampleInventory(occupied bool) api.Event {
	return sampleEvent("inventory", "", sampleInventoryData(occupied))
}

func sampleInventoryData(occupied bool) api.Inventory {
	state, _ := json.Marshal(occupied)
	return api.Inventory{Ready: true, Devices: []api.Device{
		{NodeID: "1", Available: true, Label: "Den Light", Endpoints: []api.Endpoint{lightEndpoint(1)}},
		{NodeID: "2", Available: true, Label: "BILRESA", Endpoints: []api.Endpoint{buttonEndpoint(7), buttonEndpoint(8), buttonEndpoint(9)}},
		{NodeID: "3", Available: true, Label: "Presence Sensor", Endpoints: []api.Endpoint{{ID: 1, ServerClusters: []api.Cluster{{ID: 1030}}, States: []api.State{{Name: "occupancy", Value: state}}}}},
	}}
}

func occupancyUpdate(occupied bool) api.Event {
	value, _ := json.Marshal(occupied)
	return sampleEvent("attribute_updated", "3", struct {
		Path  string    `json:"path"`
		State api.State `json:"state"`
	}{"1/1030/0", api.State{Name: "occupancy", Value: value}})
}

func switchEvent(endpoint uint16, eventID uint32, fields map[string]uint8) api.Event {
	return sampleEvent("node_event", "2", struct {
		EndpointID uint16           `json:"endpoint_id"`
		ClusterID  uint32           `json:"cluster_id"`
		EventID    uint32           `json:"event_id"`
		Data       map[string]uint8 `json:"data"`
	}{endpoint, 59, eventID, fields})
}

func sampleEvent(kind string, id api.NodeID, value any) api.Event {
	data, _ := json.Marshal(value)
	return api.Event{Type: kind, NodeID: id, Data: data, ObservedAt: time.Date(2026, 11, 3, 16, 40, 20, 0, time.UTC)}
}

func TestCollectionCanDecideUsingBoundPowerState(t *testing.T) {
	c := buttonConfig()
	c.Type = "group"
	c.Parameters = nil
	inputs := buttonInputs()
	inputs["targets"] = []api.EndpointBinding{endpoint("Den Light", 1), endpoint("4", 1)}
	engine, err := instantiate(t.Context(), c, inputs, []byte(`
button=input("button","switch")
targets=inputs("targets","power.on","power.off")
def group(event):
    mode = "off" if any([t.power for t in targets if t.available]) else "on"
    return [power(t, mode) for t in targets]
on(short_release(button), group)
`))
	if err != nil {
		t.Fatal(err)
	}
	inv := sampleInventoryData(false)
	other := api.Device{NodeID: "4", Available: true, Endpoints: []api.Endpoint{lightEndpoint(1)}}
	other.Endpoints[0].Power = new(true)
	inv.Devices = append(inv.Devices, other)
	engine.applyInventory(inv)
	check := func(count int, mode string) {
		t.Helper()
		f, err := engine.Feed(t.Context(), switchEvent(9, 3, nil))
		if err != nil || len(f) != 1 || len(f[0].Actions) != count {
			t.Fatalf("%+v %v", f, err)
		}
		for _, a := range f[0].Actions {
			if a.Value != mode {
				t.Fatal(a)
			}
		}
	}
	check(2, "off")
	other.Endpoints[0].Capabilities = []string{"power.on"}
	if _, err := engine.Feed(t.Context(), sampleEvent("node_updated", "4", other)); err != nil {
		t.Fatal(err)
	}
	check(1, "on")
	if !strings.Contains(engine.bindings()[2].Error, "power.off") {
		t.Fatal(engine.bindings())
	}
}
