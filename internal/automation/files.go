package automation

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/andrewhowdencom/matterctl/internal/api"
)

// Config identifies an instance and its behaviour.
type Config struct {
	ID         string
	Name       string `yaml:"name,omitempty"`
	Type       string
	Parameters map[string]any `yaml:"parameters,omitempty"`
}

// Program keeps a failed instance visible without losing its healthy peers.
type Program struct {
	Info   api.Automation
	Engine *Engine
}

// ProgramSet keeps the same binding snapshot for validation, preview and live edits.
type ProgramSet struct {
	Programs        []Program
	path, directory string
	state           automationFile
	migrate         bool
}

// LoadDefaultPrograms imports the previous default only when the new file is
// absent. Explicit paths always refer to exactly the file the operator chose.
func LoadDefaultPrograms(ctx context.Context, directory string, legacy []Config, stateDir string) (*ProgramSet, error) {
	path := filepath.Join(stateDir, "automations.yaml")
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		return LoadPrograms(ctx, directory, legacy, path)
	}
	old := filepath.Join(stateDir, "bindings.yaml")
	if _, err := os.Lstat(old); os.IsNotExist(err) {
		return LoadPrograms(ctx, directory, legacy, path)
	}
	set, err := LoadPrograms(ctx, directory, legacy, old)
	if err != nil {
		return nil, err
	}
	// The old file remains intact for rollback. Only serve calls Migrate.
	set.path, set.migrate = path, true
	return set, nil
}

func LoadPrograms(ctx context.Context, directory string, legacy []Config, path string) (*ProgramSet, error) {
	state, migrate, err := readAutomations(path, legacy)
	if err != nil {
		return nil, fmt.Errorf("read automations: %w", err)
	}
	set := &ProgramSet{path: path, directory: directory, state: state, migrate: migrate}
	seen := map[string]bool{}
	for i, saved := range state.Automations {
		c := saved.Config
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
			p.Engine, err = instantiate(ctx, c, saved.Inputs, source)
		}
		if err != nil {
			p.Info.Error = err.Error()
		} else {
			p.Info.Revision = p.Engine.revision
			p.Info.Rules = p.Engine.RuleCount()
			p.Info.Bindings = p.Engine.bindings()
		}
		p.Info.Status = instanceStatus(p.Info)
		set.Programs = append(set.Programs, p)
	}
	return set, nil
}

// Bundle the two-button definition so upgrades keep installed single-button
// presets working without replacing any operator-owned files.
//
//go:embed bilresa-two-button.star
var twoButtonSource []byte

const twoButtonType = "bilresa-two-button"

// Native definitions use the same input and subscription functions as scripts.
var builtins = map[string]func(*Engine) error{
	"button-power": (*Engine).buttonPower,
}

func definition(directory, name string) ([]byte, error) {
	if name == twoButtonType {
		return twoButtonSource, nil
	}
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
	if e.usedInputs[name] {
		return nil, fmt.Errorf("repeated input %q", name)
	}
	e.usedInputs[name] = true
	for _, capability := range capabilities {
		switch capability {
		case "switch", "occupancy", "power.on", "power.off", "power.toggle", "brightness.set", "color.hue_saturation", "color.temperature":
		default:
			return nil, fmt.Errorf("unknown capability %q", capability)
		}
	}
	entries := e.inputs[name]
	if !many && len(entries) > 1 {
		return nil, fmt.Errorf("input %q accepts only one endpoint", name)
	}
	if len(entries) == 0 {
		// Retain a disconnected reference so handlers can still register,
		// and a future edit can discover and reconnect the role.
		ref := &deviceRef{role: name, capabilities: capabilities, many: many, problem: "Unbound"}
		e.references = append(e.references, ref)
		return []*deviceRef{ref}, nil
	}
	var refs []*deviceRef
	for _, entry := range entries {
		selector := entry.Device
		if entry.Endpoint == 0 || selector == "" || strings.TrimSpace(selector) != selector {
			return nil, fmt.Errorf("input %q requires device and endpoint (1–65535)", name)
		}
		ref := &deviceRef{many: many, selector: selector, endpoint: entry.Endpoint, role: name, capabilities: capabilities, problem: "Waiting for inventory"}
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
	if !ok && e.missing != nil {
		// During a preview, continue registration to discover sibling fields.
		if !e.usedParams[name] {
			*e.missing = append(*e.missing, name)
			e.usedParams[name] = true
		}
		return "", nil
	}
	if !ok {
		return nil, fmt.Errorf("missing parameter %q", name)
	}
	e.usedParams[name] = true
	return value, nil
}

func instantiate(ctx context.Context, c Config, inputs api.BindingInputs, source []byte) (*Engine, error) {
	return register(ctx, c, inputs, source, nil)
}

func register(ctx context.Context, c Config, inputs api.BindingInputs, source []byte, missing *[]string) (*Engine, error) {
	e := &Engine{
		missing: missing,
		source:  source, inputs: inputs, config: c, registering: true,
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
	for name := range inputs {
		if !e.usedInputs[name] {
			return nil, fmt.Errorf("unknown binding %q", name)
		}
	}
	for name := range c.Parameters {
		if !e.usedParams[name] {
			return nil, fmt.Errorf("unknown parameter %q", name)
		}
	}
	data, err := json.Marshal(struct {
		Config Config
		Inputs api.BindingInputs `json:",omitempty"`
	}{c, inputs})
	if err != nil {
		return nil, fmt.Errorf("encode automation revision: %w", err)
	}
	sum := sha256.Sum256(append(data, source...))
	e.revision = fmt.Sprintf("%x", sum[:6])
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
