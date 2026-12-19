package automation

import (
	"fmt"
	"time"

	"github.com/andrewhowdencom/matterctl/internal/api"
	"go.starlark.net/starlark"
)

// Signal is a device event after Matter-specific details have been interpreted.
type Signal struct {
	Kind       string     `json:"kind"`
	NodeID     api.NodeID `json:"node_id"`
	Endpoint   uint16     `json:"endpoint"`
	Steps      int        `json:"steps,omitempty"`
	ObservedAt time.Time  `json:"observed_at"`
}

// Action describes a requested operation.
type Action struct {
	Kind     string     `json:"kind"`
	NodeID   api.NodeID `json:"node_id"`
	Endpoint uint16     `json:"endpoint"`
	Value    any        `json:"value,omitempty"`
}

type Firing struct {
	Rule    int           `json:"rule"`
	Signal  Signal        `json:"signal"`
	Actions []Action      `json:"actions"`
	Skipped []api.Binding `json:"skipped,omitempty"`
}

type deviceRef struct {
	many                 bool
	role, problem, label string
	capabilities         []string
	power                *bool
	source               bool
	selector             string
	endpoint             uint16
	resolved             api.NodeID
}

func (r *deviceRef) String() string        { return fmt.Sprintf("device(%q)", r.selector) }
func (r *deviceRef) Type() string          { return "device" }
func (r *deviceRef) Freeze()               {}
func (r *deviceRef) Truth() starlark.Bool  { return starlark.True }
func (r *deviceRef) Hash() (uint32, error) { return 0, fmt.Errorf("device is not hashable") }

type trigger struct {
	kind   string
	device *deviceRef
	down   *deviceRef
}

func (t *trigger) String() string        { return t.kind }
func (t *trigger) Type() string          { return "trigger" }
func (t *trigger) Freeze()               {}
func (t *trigger) Truth() starlark.Bool  { return starlark.True }
func (t *trigger) Hash() (uint32, error) { return 0, fmt.Errorf("trigger is not hashable") }

type actionValue struct {
	kind   string
	device *deviceRef
	value  any
}

func (a *actionValue) String() string        { return a.kind }
func (a *actionValue) Type() string          { return "action" }
func (a *actionValue) Freeze()               {}
func (a *actionValue) Truth() starlark.Bool  { return starlark.True }
func (a *actionValue) Hash() (uint32, error) { return 0, fmt.Errorf("action is not hashable") }

func (r *deviceRef) AttrNames() []string {
	return []string{"available", "endpoint", "node_id", "power"}
}
func (r *deviceRef) Attr(name string) (starlark.Value, error) {
	switch name {
	case "available":
		return starlark.Bool(r.problem == ""), nil
	case "power":
		if r.problem != "" || r.power == nil {
			return starlark.None, nil
		}
		return starlark.Bool(*r.power), nil
	case "endpoint":
		return starlark.MakeInt(int(r.endpoint)), nil
	case "node_id":
		return starlark.String(r.resolved), nil
	}
	return nil, nil
}
