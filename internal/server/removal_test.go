package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/andrewhowdencom/matterctl/internal/api"
	"github.com/andrewhowdencom/matterctl/internal/client"
)

type removalStub func(context.Context, api.NodeID) (api.RemovalResult, error)

func (s removalStub) Remove(ctx context.Context, id api.NodeID) (api.RemovalResult, error) {
	return s(ctx, id)
}

func TestRemovalHTTPValidatesTargetAndOrigin(t *testing.T) {
	for _, tt := range []struct {
		name, target, origin string
		want                 int
	}{
		{"browser", "18446744069414584320", "http://matterctl.local:8081", http.StatusOK},
		{"cli", "18446744069414584320", "", http.StatusOK},
		{"foreign", "18446744069414584320", "http://elsewhere", http.StatusForbidden},
		{"opaque", "18446744069414584320", "null", http.StatusForbidden},
		{"label", "Den%20Light", "", http.StatusBadRequest},
		{"overflow", "18446744073709551616", "", http.StatusBadRequest},
	} {
		t.Run(tt.name, func(t *testing.T) {
			called := false
			source := removalStub(func(ctx context.Context, id api.NodeID) (api.RemovalResult, error) {
				called = true
				if deadline, ok := ctx.Deadline(); !ok || time.Until(deadline) > api.RemovalTimeout || id != "18446744069414584320" {
					t.Errorf("id=%q, deadline=%v", id, deadline)
				}
				return api.RemovalResult{NodeID: id, ConfirmedAt: time.Now().UTC()}, nil
			})
			r := httptest.NewRequest(http.MethodDelete, "http://matterctl.local:8081"+api.DevicesPath+"/"+tt.target, nil)
			if tt.origin != "" {
				r.Header.Set("Origin", tt.origin)
			}
			w := httptest.NewRecorder()
			handler(slog.New(slog.NewTextHandler(io.Discard, nil)), WithRemoval(source)).ServeHTTP(w, r)
			if w.Code != tt.want || called != (tt.want == http.StatusOK) || w.Header().Get("Cache-Control") != "no-store" || !json.Valid(w.Body.Bytes()) {
				t.Fatalf("status=%d called=%t body=%s", w.Code, called, w.Body)
			}
		})
	}
}

func TestRemovalHTTPAndClientDistinguishAbsentAndUncertain(t *testing.T) {
	for _, tt := range []struct {
		name string
		err  error
		want int
	}{
		{"removed", nil, 200},
		{"not found", api.ErrNotFound, 404},
		{"busy", api.ErrBusy, 409},
		{"rejected", api.ErrRemovalRejected, 422},
		{"not connected", api.ErrUnavailable, 503},
		{"disconnected after sending", errors.Join(api.ErrRemovalUnknown, api.ErrUnavailable), 504},
	} {
		t.Run(tt.name, func(t *testing.T) {
			source := removalStub(func(_ context.Context, id api.NodeID) (api.RemovalResult, error) {
				return api.RemovalResult{NodeID: id, ConfirmedAt: time.Now().UTC()}, tt.err
			})
			s := httptest.NewServer(handler(slog.New(slog.NewTextHandler(io.Discard, nil)), WithRemoval(source)))
			defer s.Close()
			c, err := client.New(s.URL)
			if err != nil {
				t.Fatal(err)
			}
			result, err := c.Remove(context.Background(), "1")
			if tt.err == nil {
				if err != nil || result.NodeID != "1" || result.ConfirmedAt.IsZero() {
					t.Fatalf("result=%+v err=%v", result, err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), "HTTP "+strconv.Itoa(tt.want)) || errors.Is(err, api.ErrRemovalUnknown) != (tt.want == 504) {
				t.Fatalf("wrong outcome: %v", err)
			}
		})
	}
}
