package automation

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"slices"
	"sync"
	"testing"

	"github.com/andrewhowdencom/matterctl/internal/api"
)

type pauseMemory struct{ values map[string]bool }

func (p *pauseMemory) SetPaused(_ context.Context, file string, paused bool) error {
	p.values[file] = paused
	return nil
}
func (p *pauseMemory) PausedFiles(context.Context) (map[string]bool, error) {
	copy := map[string]bool{}
	for key, value := range p.values {
		copy[key] = value
	}
	return copy, nil
}

type historyMemory struct {
	mu      sync.Mutex
	entries []api.HistoryEntry
}

func (r *historyMemory) Record(entry api.HistoryEntry) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.entries = append(r.entries, entry)
}

func TestManagerKeepsHealthyInstanceAndDurablePause(t *testing.T) {
	c := buttonConfig()
	c.ID = "good"
	other := buttonConfig()
	other.ID = "other"
	programs, err := LoadPrograms(t.Context(), t.TempDir(), []Config{{ID: "bad", Type: "missing"}, c, other}, t.TempDir()+"/automations.yaml")
	if err != nil {
		t.Fatal(err)
	}
	pauses := &pauseMemory{values: map[string]bool{}}
	records := &historyMemory{}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	manager, err := NewManager(t.Context(), programs, pauses, records, logger)
	if err != nil {
		t.Fatal(err)
	}
	files, err := manager.Automations(t.Context())
	if err != nil || len(files) != 3 || files[0].Status != "failed" || files[1].Error != "" {
		t.Fatalf("files = %#v, %v", files, err)
	}
	if _, err := manager.SetAutomationPaused(t.Context(), "good", true); err != nil {
		t.Fatal(err)
	}
	manager, err = NewManager(t.Context(), programs, pauses, records, logger)
	if err != nil {
		t.Fatal(err)
	}
	files, _ = manager.Automations(t.Context())
	if files[1].Status != "paused" || files[2].Paused {
		t.Fatalf("pause did not survive restart: %#v", files[1])
	}
}

func TestManagerPauseStopsRemainingActions(t *testing.T) {
	pauses := &pauseMemory{values: map[string]bool{}}
	records := &historyMemory{}
	manager := &Manager{
		byID: map[string]*instance{}, pauses: pauses, recorder: records,
		logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	file := &instance{info: api.Automation{ID: "den", Status: "active", Revision: "abc"}}
	manager.instances = []*instance{file}
	manager.byID[file.info.ID] = file
	calls := 0
	executor := automationExecutor(func(ctx context.Context, _ Action) error {
		calls++
		if calls == 1 {
			_, err := manager.SetAutomationPaused(ctx, "den", true)
			return err
		}
		return errors.New("second action should not run")
	})
	d := &dispatch{queues: map[target]chan func(){}}
	manager.executeFiring(t.Context(), executor, file, Firing{
		Rule: 1, Signal: Signal{Kind: "button.single_press", NodeID: "2", Endpoint: 1},
		Actions: []Action{{Kind: "power", NodeID: "1", Endpoint: 1}, {Kind: "brightness", NodeID: "1", Endpoint: 1}},
	}, d)
	d.close()
	if calls != 1 {
		t.Fatalf("executed %d actions after pause", calls)
	}
	if !slices.ContainsFunc(records.entries, func(entry api.HistoryEntry) bool {
		return entry.Kind == "automation.action" && entry.Outcome == "skipped"
	}) {
		t.Fatalf("missing skipped action record: %#v", records.entries)
	}
}

func TestQueuedCommandsDoNotReplayAfterTargetRecovery(t *testing.T) {
	path := t.TempDir() + "/automations.yaml"
	if err := writeLegacyBindings(t, path, map[string]api.BindingInputs{"test": buttonInputs()}); err != nil {
		t.Fatal(err)
	}
	programs, err := LoadPrograms(t.Context(), t.TempDir(), []Config{buttonConfig()}, path)
	if err != nil {
		t.Fatal(err)
	}
	manager, err := NewManager(t.Context(), programs, &pauseMemory{}, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	item := manager.instances[0]
	inventory := sampleInventoryData(false)
	item.engine.applyInventory(inventory)
	manager.refresh(item)
	d := &dispatch{queues: map[target]chan func(){}}
	blocked := make(chan struct{})
	d.submit(target{"1", 1}, func() { <-blocked })
	var executed []any
	executor := automationExecutor(func(_ context.Context, a Action) error { executed = append(executed, a.Value); return nil })
	send := func(value string) {
		manager.executeFiring(t.Context(), executor, item, Firing{Signal: Signal{NodeID: "2", Endpoint: 9}, Actions: []Action{{Kind: "power", NodeID: "1", Endpoint: 1, Value: value}}}, d)
	}
	send("off")
	for _, available := range []bool{false, true} {
		inventory.Devices[0].Available = available
		item.engine.applyInventory(inventory)
		manager.refresh(item)
	}
	send("on")
	close(blocked)
	d.close()
	if len(executed) != 1 || executed[0] != "on" {
		t.Fatalf("executed %v", executed)
	}
}
