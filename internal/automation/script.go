package automation

import (
	"context"
	"fmt"
	"slices"

	"github.com/andrewhowdencom/matterctl/internal/api"
	"go.starlark.net/starlark"
	"go.starlark.net/syntax"
)

type rule struct {
	trigger *trigger
	handler func(context.Context, Signal) ([]*actionValue, error)
}

// Engine owns the subscriptions and endpoint references of one instance.
type Engine struct {
	revision               string
	source                 []byte
	inputs                 api.BindingInputs
	config                 Config
	usedInputs, usedParams map[string]bool
	missing                *[]string
	rules                  []rule
	references             []*deviceRef
	registering            bool
	ready                  bool
	devices                map[api.NodeID]api.Device
	occupancy              map[occupancyKey]bool
}

func (e *Engine) RuleCount() int { return len(e.rules) }

func (e *Engine) loadScript(ctx context.Context, filename string, source []byte) error {
	if len(source) == 0 || len(source) > 1<<20 {
		return fmt.Errorf("definition must contain 1 byte to 1 MiB")
	}
	predeclared := starlark.StringDict{
		"input":                      starlark.NewBuiltin("input", e.bind),
		"inputs":                     starlark.NewBuiltin("inputs", e.bind),
		"parameter":                  starlark.NewBuiltin("parameter", e.param),
		"occupied":                   starlark.NewBuiltin("occupied", triggerBuiltin("occupancy.enter")),
		"unoccupied":                 starlark.NewBuiltin("unoccupied", triggerBuiltin("occupancy.exit")),
		"short_press":                starlark.NewBuiltin("short_press", triggerBuiltin("button.short_press")),
		"short_release":              starlark.NewBuiltin("short_release", triggerBuiltin("button.short_press")),
		"single_press":               starlark.NewBuiltin("single_press", triggerBuiltin("button.single_press")),
		"double_press":               starlark.NewBuiltin("double_press", triggerBuiltin("button.double_press")),
		"long_press":                 starlark.NewBuiltin("long_press", triggerBuiltin("button.long_press")),
		"wheel":                      starlark.NewBuiltin("wheel", triggerBuiltin("wheel.turn")),
		"wheel_step":                 starlark.NewBuiltin("wheel_step", triggerBuiltin("wheel.step")),
		"on":                         starlark.NewBuiltin("on", e.on),
		"power":                      starlark.NewBuiltin("power", actionBuiltin("power")),
		"toggle":                     starlark.NewBuiltin("toggle", actionBuiltin("toggle")),
		"brightness":                 starlark.NewBuiltin("brightness", actionBuiltin("brightness")),
		"adjust_brightness":          starlark.NewBuiltin("adjust_brightness", actionBuiltin("adjust_brightness")),
		"colour_temperature":         starlark.NewBuiltin("colour_temperature", actionBuiltin("colour_temperature")),
		"adjust_colour_temperature":  starlark.NewBuiltin("adjust_colour_temperature", actionBuiltin("adjust_colour_temperature")),
		"adjust_colour":              starlark.NewBuiltin("adjust_colour", actionBuiltin("adjust_colour")),
		"warmest_colour_temperature": starlark.NewBuiltin("warmest_colour_temperature", actionBuiltin("warmest_colour_temperature")),
	}
	thread := &starlark.Thread{Name: "automation registration"}
	thread.SetMaxExecutionSteps(100_000)
	stop := context.AfterFunc(ctx, func() { thread.Cancel("registration canceled") })
	defer stop()
	if _, err := starlark.ExecFileOptions(&syntax.FileOptions{}, thread, filename, source, predeclared); err != nil {
		return fmt.Errorf("load automation rules: %w", err)
	}
	return nil
}

func (e *Engine) bind(_ *starlark.Thread, fn *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	if !e.registering {
		return nil, fmt.Errorf("inputs must be declared at load time")
	}
	if len(kwargs) != 0 || len(args) < 2 {
		return nil, fmt.Errorf("%s requires a name and at least one capability", fn.Name())
	}
	var fields []string
	for _, arg := range args {
		value, ok := starlark.AsString(arg)
		if !ok {
			return nil, fmt.Errorf("%s expects strings", fn.Name())
		}
		fields = append(fields, value)
	}
	refs, err := e.input(fields[0], fn.Name() == "inputs", fields[1:]...)
	if err != nil {
		return nil, err
	}
	if fn.Name() == "input" {
		return refs[0], nil
	}
	result := make(starlark.Tuple, len(refs))
	for i, r := range refs {
		result[i] = r
	}
	return result, nil
}

func (e *Engine) param(_ *starlark.Thread, fn *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	if !e.registering {
		return nil, fmt.Errorf("parameters must be declared at load time")
	}
	var name string
	if err := starlark.UnpackArgs(fn.Name(), args, kwargs, "name", &name); err != nil {
		return nil, err
	}
	v, err := e.parameter(name)
	if err != nil {
		return nil, err
	}
	switch x := v.(type) {
	case string:
		return starlark.String(x), nil
	case int:
		return starlark.MakeInt(x), nil
	case bool:
		return starlark.Bool(x), nil
	case float64:
		return starlark.Float(x), nil
	}
	return nil, fmt.Errorf("parameter %q must be a scalar", name)
}

func triggerBuiltin(kind string) func(*starlark.Thread, *starlark.Builtin, starlark.Tuple, []starlark.Tuple) (starlark.Value, error) {
	return func(_ *starlark.Thread, fn *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
		t := &trigger{kind: kind}
		if kind == "wheel.turn" || kind == "wheel.step" {
			if err := starlark.UnpackArgs(fn.Name(), args, kwargs, "up", &t.device, "down", &t.down); err != nil {
				return nil, err
			}
			if t.down == t.device || !slices.Contains(t.down.capabilities, "switch") {
				return nil, fmt.Errorf("wheel needs two switch inputs")
			}
		} else if err := starlark.UnpackArgs(fn.Name(), args, kwargs, "device", &t.device); err != nil {
			return nil, err
		}
		want := "switch"
		if kind == "occupancy.enter" || kind == "occupancy.exit" {
			want = "occupancy"
		}
		if !slices.Contains(t.device.capabilities, want) {
			return nil, fmt.Errorf("%s requires %s input", fn.Name(), want)
		}
		return t, nil
	}
}

func (e *Engine) subscribe(t *trigger, handler func(context.Context, Signal) ([]*actionValue, error)) {
	t.device.source = true
	if t.down != nil {
		t.down.source = true
	}
	e.rules = append(e.rules, rule{trigger: t, handler: handler})
}

func (e *Engine) on(_ *starlark.Thread, fn *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	if !e.registering {
		return nil, fmt.Errorf("on() is only available while loading rules")
	}
	if len(kwargs) != 0 || len(args) != 2 {
		return nil, fmt.Errorf("%s requires a trigger and a handler", fn.Name())
	}
	trigger, ok := args[0].(*trigger)
	if !ok {
		return nil, fmt.Errorf("on requires a trigger")
	}
	handler, ok := args[1].(starlark.Callable)
	if !ok {
		return nil, fmt.Errorf("on requires a function")
	}
	if len(e.rules) >= 256 {
		return nil, fmt.Errorf("too many rules")
	}
	e.subscribe(trigger, func(ctx context.Context, signal Signal) ([]*actionValue, error) { return plan(ctx, handler, signal) })
	return starlark.None, nil
}

func actionBuiltin(kind string) func(*starlark.Thread, *starlark.Builtin, starlark.Tuple, []starlark.Tuple) (starlark.Value, error) {
	return func(_ *starlark.Thread, fn *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
		want := 2
		if kind == "toggle" || kind == "warmest_colour_temperature" {
			want = 1
		}
		if len(kwargs) != 0 || len(args) != want {
			if want == 1 {
				return nil, fmt.Errorf("%s requires a device", fn.Name())
			}
			return nil, fmt.Errorf("%s requires a device and a value", fn.Name())
		}
		ref, ok := args[0].(*deviceRef)
		if !ok {
			return nil, fmt.Errorf("%s requires an endpoint input", fn.Name())
		}
		if kind == "toggle" || kind == "warmest_colour_temperature" {
			return &actionValue{kind: kind, device: ref}, nil
		}
		if kind == "power" {
			mode, ok := args[1].(starlark.String)
			if !ok || (string(mode) != "on" && string(mode) != "off") {
				return nil, fmt.Errorf("power mode must be on or off")
			}
			return &actionValue{kind: kind, device: ref, value: string(mode)}, nil
		}
		value, ok := args[1].(starlark.Int)
		if !ok {
			return nil, fmt.Errorf("%s requires an integer value", fn.Name())
		}
		number, ok := value.Int64()
		if !ok {
			return nil, fmt.Errorf("%s value is out of range", fn.Name())
		}
		switch kind {
		case "brightness":
			if number < 1 || number > 100 {
				return nil, fmt.Errorf("brightness must be between 1 and 100 percent; use power off for zero")
			}
		case "adjust_brightness":
			if number < -10000 || number > 10000 {
				return nil, fmt.Errorf("brightness adjustment must be between -10000 and 10000 percentage points")
			}
		case "colour_temperature":
			if number < 1000 || number > 10000 {
				return nil, fmt.Errorf("colour temperature must be between 1000 and 10000 kelvin")
			}
		case "adjust_colour_temperature":
			if number < -10000 || number > 10000 {
				return nil, fmt.Errorf("colour temperature adjustment must be between -10000 and 10000 kelvin")
			}
		case "adjust_colour":
			if number < -3600 || number > 3600 {
				return nil, fmt.Errorf("colour adjustment must be between -3600 and 3600 degrees")
			}
		}
		return &actionValue{kind: kind, device: ref, value: number}, nil
	}
}
