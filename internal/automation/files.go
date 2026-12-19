package automation

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/andrewhowdencom/matterctl/internal/api"
)

// Config is one instance, with named endpoint inputs and scalar parameters.
// Keep input values undecoded until the definition declares their cardinality.
type Config struct {
	ID         string
	Name       string
	Type       string
	Inputs     map[string]any
	Parameters map[string]any
}

// Program keeps a failed instance visible without losing its healthy peers.
type Program struct {
	Info   api.Automation
	Engine *Engine
}

// LoadPrograms shares the same registry and validation between preview and serve.
// Only ambiguous instance identities make the whole configuration unusable.
func LoadPrograms(ctx context.Context, directory string, configs []Config) ([]Program, error) {
	seen := map[string]bool{}
	var programs []Program
	for i, c := range configs {
		if !api.ValidAutomationID(c.ID) || seen[c.ID] {
			return nil, fmt.Errorf("automation %d: invalid or duplicate id %q", i+1, c.ID)
		}
		seen[c.ID] = true
		if c.Name == "" {
			c.Name = c.ID
		}
		p := Program{Info: api.Automation{ID: c.ID, Name: c.Name, Type: c.Type}}
		source, err := definition(directory, c.Type)
		if err == nil {
			data, marshalErr := json.Marshal(c)
			if marshalErr != nil {
				return nil, marshalErr
			}
			sum := sha256.Sum256(append(data, source...))
			p.Info.Revision = fmt.Sprintf("%x", sum[:6])
			p.Engine, err = instantiate(ctx, c, source)
		}
		if err != nil {
			p.Info.Error = err.Error()
		} else {
			p.Info.Rules = p.Engine.RuleCount()
			p.Info.Bindings = p.Engine.bindings()
		}
		p.Info.Status = instanceStatus(p.Info)
		programs = append(programs, p)
	}
	return programs, nil
}

// Native definitions use the same input and subscription functions as scripts.
var builtins = map[string]func(*Engine) error{
	"button-power": (*Engine).buttonPower,
}

func definition(directory, name string) ([]byte, error) {
	if builtins[name] != nil {
		return nil, nil
	}
	if !api.ValidAutomationID(name) {
		return nil, fmt.Errorf("invalid automation type %q", name)
	}
	path := filepath.Join(directory, name+".star")
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", path)
	}
	// #nosec G304 -- type is a single validated name in the operator's directory.
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = file.Close() }()
	return io.ReadAll(io.LimitReader(file, (1<<20)+1))
}

func (e *Engine) input(name string, many bool, capabilities ...string) ([]*deviceRef, error) {
	value, ok := e.config.Inputs[name]
	if !ok || e.usedInputs[name] {
		return nil, fmt.Errorf("missing or repeated input %q", name)
	}
	e.usedInputs[name] = true
	entries := []any{value}
	if many {
		entries, ok = value.([]any)
		if !ok || len(entries) == 0 {
			return nil, fmt.Errorf("input %q requires a nonempty endpoint list", name)
		}
	}
	for _, capability := range capabilities {
		switch capability {
		case "switch", "occupancy", "power.on", "power.off", "power.toggle", "brightness.set", "color.hue_saturation", "color.temperature":
		default:
			return nil, fmt.Errorf("unknown capability %q", capability)
		}
	}
	var refs []*deviceRef
	for _, entry := range entries {
		fields, ok := entry.(map[string]any)
		selector := fmt.Sprint(fields["device"])
		endpoint, valid := fields["endpoint"].(int)
		if !ok || len(fields) != 2 || !valid || endpoint < 1 || endpoint > 65535 || strings.TrimSpace(selector) != selector || selector == "" {
			return nil, fmt.Errorf("input %q requires device and endpoint (1–65535)", name)
		}
		switch fields["device"].(type) {
		case string, int, uint64, int64:
		default:
			return nil, fmt.Errorf("input %q requires a label or node ID", name)
		}
		ref := &deviceRef{selector: selector, endpoint: uint16(endpoint), role: name, capabilities: capabilities, problem: "Waiting for inventory"}
		if id, err := api.ParseNodeID(selector); err == nil {
			ref.resolved = id
		}
		refs = append(refs, ref)
		e.references = append(e.references, ref)
	}
	return refs, nil
}

func (e *Engine) parameter(name string) (any, error) {
	value, ok := e.config.Parameters[name]
	if !ok {
		return nil, fmt.Errorf("missing parameter %q", name)
	}
	e.usedParams[name] = true
	return value, nil
}

func instantiate(ctx context.Context, c Config, source []byte) (*Engine, error) {
	e := &Engine{
		config: c, registering: true,
		usedInputs: map[string]bool{}, usedParams: map[string]bool{},
		devices: map[api.NodeID]api.Device{}, occupancy: map[occupancyKey]bool{},
	}
	var err error
	if register := builtins[c.Type]; register != nil {
		err = register(e)
	} else {
		err = e.loadScript(ctx, c.Type+".star", source)
	}
	e.registering = false
	if err != nil {
		return nil, err
	}
	if len(e.rules) == 0 {
		return nil, fmt.Errorf("definition did not register any handlers")
	}
	for name := range c.Inputs {
		if !e.usedInputs[name] {
			return nil, fmt.Errorf("unknown input %q", name)
		}
	}
	for name := range c.Parameters {
		if !e.usedParams[name] {
			return nil, fmt.Errorf("unknown parameter %q", name)
		}
	}
	return e, nil
}

func (e *Engine) buttonPower() error {
	value, err := e.parameter("power")
	if err != nil {
		return err
	}
	mode, _ := value.(string)
	if mode != "on" && mode != "off" {
		return fmt.Errorf("power must be on or off")
	}
	buttons, err := e.input("button", false, "switch")
	if err != nil {
		return err
	}
	targets, err := e.input("targets", true, "power."+mode)
	if err != nil {
		return err
	}
	e.subscribe(&trigger{device: buttons[0], kind: "button.short_press"}, func(context.Context, Signal) ([]*actionValue, error) {
		var plan []*actionValue
		for _, target := range targets {
			plan = append(plan, &actionValue{kind: "power", device: target, value: mode})
		}
		return plan, nil
	})
	return nil
}
