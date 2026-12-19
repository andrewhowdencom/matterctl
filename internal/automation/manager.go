package automation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/andrewhowdencom/matterctl/internal/api"
)

type PauseStore interface {
	SetPaused(context.Context, string, bool) error
	PausedFiles(context.Context) (map[string]bool, error)
}

type ActivityRecorder interface{ Record(api.HistoryEntry) }

type instance struct {
	info       api.Automation
	engine     *Engine
	pauseEpoch uint64
	epoch      map[target]uint64
}

// Manager keeps runtime binding health and durable instance pauses.
type Manager struct {
	// Serialize engine replacement with stream updates. Acquire before mu.
	events          sync.Mutex
	automationsPath string
	state           automationFile
	directory       string
	baseline        Engine
	startupPauses   map[string]bool
	mu              sync.RWMutex
	instances       []*instance
	byID            map[string]*instance
	pauses          PauseStore
	recorder        ActivityRecorder
	logger          *slog.Logger
	sequence        atomic.Uint64
	startupError    string
}

func DisabledManager(err error) *Manager {
	return &Manager{byID: map[string]*instance{}, startupError: err.Error()}
}

func NewManager(ctx context.Context, set *ProgramSet, pauses PauseStore, recorder ActivityRecorder, logger *slog.Logger) (*Manager, error) {
	m := &Manager{byID: map[string]*instance{}, pauses: pauses, recorder: recorder, logger: logger, automationsPath: set.path, state: set.state, directory: set.directory}
	paused, err := pauses.PausedFiles(ctx)
	if err != nil {
		return nil, fmt.Errorf("read persisted automation pauses: %w", err)
	}
	m.baseline.applyInventory(api.Inventory{})
	m.startupPauses = paused
	for _, p := range set.Programs {
		item := &instance{info: p.Info, engine: p.Engine, epoch: map[target]uint64{}}
		id := item.info.ID
		item.info.Paused = paused[id]
		item.info.Status = instanceStatus(item.info)
		m.instances = append(m.instances, item)
		m.byID[id] = item
		if item.info.Error != "" || item.info.Paused {
			m.recordStatus(item)
		}
	}
	return m, nil
}

func (m *Manager) recordStatus(item *instance) {
	i := item.info
	summary := i.Name + " " + i.Status
	if i.Error != "" {
		summary += " (" + i.Error + ")"
	}
	m.record(api.HistoryEntry{Kind: "automation.status", Summary: summary,
		File: i.ID, Revision: i.Revision, Outcome: i.Status, Details: mustActionJSON(i.Bindings)})
}

func instanceStatus(info api.Automation) string {
	if info.Paused {
		return "paused"
	}
	if info.Error != "" {
		return "failed"
	}
	var source, target, hasTarget, degraded bool
	for _, b := range info.Bindings {
		if !b.Source {
			hasTarget = true
		}
		if b.Error != "" {
			degraded = true
			continue
		}
		if b.Source {
			source = true
		} else {
			target = true
		}
	}
	if !source || hasTarget && !target {
		return "failed"
	}
	if degraded {
		return "degraded"
	}
	return "active"
}

func (m *Manager) Automations(ctx context.Context) ([]api.Automation, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.startupError != "" {
		return []api.Automation{{Name: "(all automations)", Status: "failed", Error: m.startupError}}, nil
	}
	instances := make([]api.Automation, 0, len(m.instances))
	for _, item := range m.instances {
		instances = append(instances, item.info)
	}
	return instances, nil
}

func (m *Manager) SetAutomationPaused(ctx context.Context, name string, paused bool) (api.Automation, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.startupError != "" {
		return api.Automation{}, api.ErrUnavailable
	}
	item, found := m.byID[name]
	if !found {
		return api.Automation{}, api.ErrNotFound
	}
	if item.info.Paused == paused {
		return item.info, nil
	}
	if err := m.pauses.SetPaused(ctx, name, paused); err != nil {
		return api.Automation{}, fmt.Errorf("persist automation pause: %w", err)
	}
	item.pauseEpoch++
	item.info.Paused = paused
	item.info.Status = instanceStatus(item.info)
	action := "resumed"
	if paused {
		action = "paused"
	}
	m.record(api.HistoryEntry{Kind: "automation.pause", Summary: name + " " + action,
		File: name, Revision: item.info.Revision, Outcome: action})
	return item.info, nil
}

// Update the immutable API snapshot. Invalidate queued commands for a
// disappearing source or target even if it recovers before the queue drains.
func (m *Manager) refresh(item *instance) {
	next := item.engine.bindings()
	m.mu.Lock()
	defer m.mu.Unlock()
	// Selectors, capabilities and roles never change after registration.
	if slices.EqualFunc(next, item.info.Bindings, func(a, b api.Binding) bool {
		return a.NodeID == b.NodeID && a.Error == b.Error && a.Label == b.Label
	}) {
		return
	}
	for i, b := range next {
		if b.Error != "" && item.info.Bindings[i].Error == "" {
			item.epoch[target{b.NodeID, b.Endpoint}]++
		}
	}
	item.info.Bindings = next
	item.info.Status = instanceStatus(item.info)
	m.recordStatus(item)
}

type ticket struct{ pause, source, destination uint64 }

func (m *Manager) ticket(item *instance, src, dst target) (ticket, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return ticket{item.pauseEpoch, item.epoch[src], item.epoch[dst]}, item.info.Paused
}

func (m *Manager) record(entry api.HistoryEntry) {
	if m.recorder == nil {
		return
	}
	if entry.ObservedAt.IsZero() {
		entry.ObservedAt = time.Now().UTC()
	}
	m.recorder.Record(entry)
}

// Run evaluates active and paused instances from the same projected event stream.
// Paused instances consume inputs to keep baselines current but send no actions.
func (m *Manager) Run(ctx context.Context, source api.DeviceSource, executor Executor) {
	if m.startupError != "" {
		return
	}

	d := &dispatch{queues: map[target]chan func(){}}
	defer d.close()
	for ctx.Err() == nil {
		stream, err := source.Watch(ctx, "")
		if err == nil {
			m.logger.Info("automation stream connected")
			for event := range stream {
				if ctx.Err() != nil {
					return
				}
				update, decodeErr := decode(event)
				if decodeErr != nil {
					m.record(api.HistoryEntry{Kind: "automation.error", Summary: decodeErr.Error(), NodeID: event.NodeID, Outcome: "failed"})
					continue
				}
				m.events.Lock()
				// Track inventory and occupancy even before the first instance.
				if event.Type != "node_event" {
					_, _ = m.baseline.feed(ctx, event, &update)
				}
				for _, item := range m.instances {
					if item.engine == nil {
						continue
					}
					firings, feedErr := item.engine.feed(ctx, event, &update)
					if event.Type != "node_event" {
						m.refresh(item)
					}
					if feedErr != nil {
						m.record(api.HistoryEntry{Kind: "automation.error", Summary: item.info.ID + ": " + feedErr.Error(),
							File: item.info.ID, Revision: item.info.Revision, NodeID: event.NodeID, Outcome: "failed"})
						m.logger.Warn("automation event rejected", "instance", item.info.ID, "event", event.Type, "error", feedErr)
						continue
					}
					for _, firing := range firings {
						m.executeFiring(ctx, executor, item, firing, d)
					}
				}
				m.events.Unlock()
			}
			if ctx.Err() != nil {
				return
			}
			err = api.ErrUnavailable
		}
		m.events.Lock()
		m.baseline.applyInventory(api.Inventory{})
		for _, item := range m.instances {
			if item.engine != nil {
				item.engine.applyInventory(api.Inventory{})
				m.refresh(item)
			}
		}
		m.events.Unlock()
		m.record(api.HistoryEntry{Kind: "automation.stream_gap",
			Summary: "automation event stream interrupted; resubscribing", Outcome: "unknown"})
		m.logger.Warn("automation stream interrupted; resubscribing", "error", err)
		timer := time.NewTimer(time.Second)
		select {
		case <-ctx.Done():
			timer.Stop()
		case <-timer.C:
		}
	}
}

func (m *Manager) executeFiring(ctx context.Context, executor Executor, item *instance, firing Firing, d *dispatch) {
	runID := fmt.Sprintf("%d-%d", time.Now().UTC().UnixNano(), m.sequence.Add(1))
	related := []api.NodeID{firing.Signal.NodeID}
	for _, action := range firing.Actions {
		related = append(related, action.NodeID)
	}
	for _, b := range firing.Skipped {
		if b.NodeID != "" {
			related = append(related, b.NodeID)
		}
	}
	slices.Sort(related)
	related = slices.Compact(related)
	outcome := "planned"
	if len(firing.Actions) == 0 {
		outcome = "no_action"
		if len(firing.Skipped) > 0 {
			outcome = "skipped"
		}
	}
	src := target{firing.Signal.NodeID, firing.Signal.Endpoint}
	initial, paused := m.ticket(item, src, target{})
	if paused {
		outcome = "paused"
	}
	m.record(api.HistoryEntry{Kind: "automation.rule",
		Summary: fmt.Sprintf("%s rule %d received %s: %s", item.info.ID, firing.Rule, firing.Signal.Kind, outcome),
		NodeID:  firing.Signal.NodeID, Endpoint: &firing.Signal.Endpoint, RelatedNodes: related,
		File: item.info.ID, Revision: item.info.Revision, Rule: firing.Rule, RunID: runID,
		Outcome: outcome, Details: mustActionJSON(firing)})
	if outcome != "planned" {
		return
	}
	groups := map[target][]Action{}
	for _, a := range firing.Actions {
		key := target{a.NodeID, a.Endpoint}
		groups[key] = append(groups[key], a)
	}
	for key, actions := range groups {
		stamp, _ := m.ticket(item, src, key)
		stamp.pause = initial.pause
		entry := api.HistoryEntry{
			Kind: "automation.action", File: item.info.ID, Revision: item.info.Revision,
			NodeID: key.node, Endpoint: &key.endpoint, RelatedNodes: related, Rule: firing.Rule, RunID: runID,
		}
		work := func() {
			for _, action := range actions {
				if ctx.Err() != nil {
					return
				}
				current, paused := m.ticket(item, src, key)
				if paused || current != stamp {
					entry.Summary = fmt.Sprintf("%s %s on node %s skipped after pause, binding change or outage", entry.File, action.Kind, action.NodeID)
					entry.Outcome = "skipped"
					entry.Details = mustActionJSON(action)
					m.record(entry)
					return
				}
				if !m.executeAction(ctx, executor, entry, action) {
					return
				}
			}
		}
		if !d.submit(key, work) {
			entry.Summary = "Target queue full, actions skipped"
			entry.Outcome = "skipped"
			m.record(entry)
		}
	}
}

func (m *Manager) executeAction(ctx context.Context, executor Executor, entry api.HistoryEntry, action Action) bool {
	err := executor.Execute(ctx, action)
	entry.Outcome = "confirmed"
	if err != nil {
		entry.Outcome = "failed"
		if errors.Is(err, api.ErrUnconfirmed) || errors.Is(err, context.DeadlineExceeded) {
			entry.Outcome = "unknown"
		}
	}
	entry.Summary = fmt.Sprintf("%s %s on node %s: %s", entry.File, action.Kind, action.NodeID, entry.Outcome)
	if err != nil {
		entry.Summary += " (" + err.Error() + ")"
		m.logger.Error("automation action failed", "instance", entry.File, "rule", entry.Rule, "action", action.Kind, "error", err)
	}
	entry.Details = mustActionJSON(action)
	m.record(entry)
	return err == nil
}

func mustActionJSON(value any) json.RawMessage {
	data, _ := json.Marshal(value)
	return data
}
