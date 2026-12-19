package api

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"time"
)

const (
	HistoryPath     = "/api/v1/history"
	AutomationsPath = "/api/v1/automations"
)

// HistoryEntry is a durable, projected household observation. RelatedNodes
// includes trigger and target devices so either device can select the run.
type HistoryEntry struct {
	ID           int64           `json:"id"`
	ObservedAt   time.Time       `json:"observed_at"`
	Kind         string          `json:"kind"`
	Summary      string          `json:"summary"`
	NodeID       NodeID          `json:"node_id,omitempty"`
	RelatedNodes []NodeID        `json:"related_nodes,omitempty"`
	DeviceLabel  string          `json:"device_label,omitempty"`
	Endpoint     *uint16         `json:"endpoint,omitempty"`
	File         string          `json:"file,omitempty"`
	Revision     string          `json:"revision,omitempty"`
	Rule         int             `json:"rule,omitempty"`
	RunID        string          `json:"run_id,omitempty"`
	Outcome      string          `json:"outcome,omitempty"`
	Details      json.RawMessage `json:"details,omitempty"`
}

type HistoryQuery struct {
	Since   time.Time
	Until   time.Time
	Device  NodeID
	File    string
	Kind    string
	Outcome string
	RunID   string
	Before  int64
	After   int64
	Limit   int
}

type RecordingStatus struct {
	State     string     `json:"state"`
	Since     *time.Time `json:"since,omitempty"`
	LastError string     `json:"last_error,omitempty"`
}

type HistoryPage struct {
	Entries   []HistoryEntry  `json:"entries"`
	Next      int64           `json:"next,omitempty"`
	Recording RecordingStatus `json:"recording"`
}

var automationID = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]{0,95}$`)

func ValidAutomationID(id string) bool { return automationID.MatchString(id) }

var ErrStaleBindings = errors.New("bindings changed, close and reopen the editor to review the latest version")

type EndpointBinding struct {
	Device   string `json:"device" yaml:"device"`
	Endpoint uint16 `json:"endpoint" yaml:"endpoint"`
}

// BindingInputs maps role names to ordered endpoint lists. An empty list disconnects a role.
type BindingInputs map[string][]EndpointBinding

var ErrAutomationExists = errors.New("automation ID already in use")

type AutomationDraft struct {
	ID         string         `json:"id"`
	Name       string         `json:"name"`
	Type       string         `json:"type"`
	Parameters map[string]any `json:"parameters"`
	Inputs     BindingInputs  `json:"inputs"`
}

type AutomationPreview struct {
	Missing  []string  `json:"missing,omitempty"`
	Bindings []Binding `json:"bindings,omitempty"`
}

type BindingEdit struct {
	Revision string        `json:"revision"`
	Inputs   BindingInputs `json:"inputs"`
}

type Binding struct {
	Many bool `json:"many"`

	Role         string   `json:"role"`
	Device       string   `json:"device"`
	NodeID       NodeID   `json:"node_id,omitempty"`
	Label        string   `json:"label,omitempty"`
	Endpoint     uint16   `json:"endpoint"`
	Capabilities []string `json:"capabilities"`
	Source       bool     `json:"source"`
	Error        string   `json:"error,omitempty"`
}

type Automation struct {
	ID       string    `json:"id"`
	Type     string    `json:"type"`
	Bindings []Binding `json:"bindings"`
	Name     string    `json:"name"`
	Revision string    `json:"revision,omitempty"`
	Rules    int       `json:"rules"`
	Status   string    `json:"status"`
	Paused   bool      `json:"paused"`
	Error    string    `json:"error,omitempty"`
}

type HistorySource interface {
	History(context.Context, HistoryQuery) (HistoryPage, error)
	HistoryEntry(context.Context, int64) (HistoryEntry, error)
	RecordingStatus() RecordingStatus
	Record(HistoryEntry)
}

type AutomationSource interface {
	AutomationTypes(context.Context) ([]string, error)
	PreviewAutomation(context.Context, AutomationDraft) (AutomationPreview, error)
	CreateAutomation(context.Context, AutomationDraft) (Automation, error)
	Automations(context.Context) ([]Automation, error)
	SetAutomationPaused(context.Context, string, bool) (Automation, error)
	SetAutomationBindings(context.Context, string, BindingEdit) (Automation, error)
}
