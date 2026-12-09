package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/andrewhowdencom/matterctl/internal/api"
)

func TestDeviceRemoveTargetsOnlyAnExactNodeLabelOrID(t *testing.T) {
	const id api.NodeID = "18446744069414584320"
	for _, tt := range []struct {
		name, target, wantError string
		flags                   []string
	}{
		{"label", "Den Light", "", []string{"--skip-confirmation", "--output", "json"}},
		{"ID", string(id), "", []string{"--skip-confirmation"}},
		{"ambiguous", "Duplicate", "use a node ID (matches: 2, 3)", []string{"--skip-confirmation"}},
		{"endpoint is not a target", "Bridged light", "device not found", []string{"--skip-confirmation"}},
		{"case sensitive", "den light", "device not found", []string{"--skip-confirmation"}},
		{"piped yes not accepted", "Den Light", "--skip-confirmation", nil},
		{"JSON does not imply consent", "Den Light", "--skip-confirmation", []string{"--output", "json"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var deletes atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var result any
				switch {
				case r.Method == http.MethodGet && r.URL.Path == api.DevicesPath:
					result = api.Inventory{Ready: true, Connection: api.Connection{State: "connected"}, Devices: []api.Device{
						{NodeID: id, Label: "Den Light", Available: false},
						{NodeID: "2", Label: "Duplicate", IsBridge: true, Endpoints: []api.Endpoint{{ID: 1, Label: "Bridged light"}}},
						{NodeID: "3", Label: "Duplicate"},
					}}
				case r.Method == http.MethodDelete && r.URL.Path == api.DevicesPath+"/"+string(id):
					deletes.Add(1)
					result = api.RemovalResult{NodeID: id, ConfirmedAt: time.Now().UTC()}
				default:
					t.Errorf("unexpected HTTP request: %s %s", r.Method, r.URL.Path)
					w.WriteHeader(http.StatusBadRequest)
				}
				if err := json.NewEncoder(w).Encode(result); err != nil {
					t.Error(err)
				}
			}))
			defer server.Close()
			t.Setenv("MATTERCTL_SKIP_CONFIRMATION", "true") // Consent is never read from config.
			cmd, err := NewCommand()
			if err != nil {
				t.Fatal(err)
			}
			var stdout, stderr bytes.Buffer
			cmd.SetOut(&stdout)
			cmd.SetErr(&stderr)
			cmd.SetIn(strings.NewReader("y\n"))
			cmd.SetArgs(append([]string{"device", "remove", tt.target, "--server.url", server.URL}, tt.flags...))
			err = cmd.Execute()
			if tt.wantError != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantError) || deletes.Load() != 0 || stdout.Len() != 0 {
					t.Fatalf("err=%v, deletes=%d, stdout=%q", err, deletes.Load(), stdout.String())
				}
				return
			}
			if err != nil || deletes.Load() != 1 || !strings.Contains(stdout.String(), string(id)) {
				t.Fatalf("err=%v, deletes=%d, stdout=%q", err, deletes.Load(), stdout.String())
			}
			if tt.name == "label" && !json.Valid(stdout.Bytes()) {
				t.Fatalf("invalid JSON result: %s", stdout.String())
			}
		})
	}
}

func TestRemovalPromptDefaultsToCancelAndWarnsForBridge(t *testing.T) {
	device := api.Device{NodeID: "42", Label: "Bridge", IsBridge: true}
	for _, tt := range []struct {
		answer string
		want   bool
	}{
		{"Y\n", true}, {"yes\n", true}, {"y", false}, {"\n", false}, {"no\n", false}, {"", false},
	} {
		var prompt bytes.Buffer
		got, err := confirmRemoval(context.Background(), strings.NewReader(tt.answer), &prompt, device)
		if err != nil || got != tt.want || !strings.Contains(prompt.String(), `"Bridge" (node 42, offline)`) ||
			!strings.Contains(prompt.String(), "all devices it exposes") || !strings.Contains(prompt.String(), "[y/N]") {
			t.Fatalf("answer=%q consent=%t err=%v prompt=%q", tt.answer, got, err, prompt.String())
		}
	}
}
