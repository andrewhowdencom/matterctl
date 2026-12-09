package matter

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"github.com/andrewhowdencom/matterctl/internal/api"
)

func TestRemoveOfflineNodeUsesSubscription(t *testing.T) {
	for _, eventFirst := range []bool{false, true} {
		name := "reply first"
		if eventFirst {
			name = "event first"
		}
		t.Run(name, func(t *testing.T) {
			n := fixtureNode(t, "18446744069414584320", "Reset light")
			n.Available = false
			other := fixtureNode(t, "2", "Keep this light")
			firstFrame := make(chan struct{})
			release := make(chan struct{})
			address := removalPeer(t, []node{n, other}, func(ctx context.Context, conn *websocket.Conn, req testRequest) error {
				if req.Command != "remove_node" || string(req.Args) != `{"node_id":18446744069414584320}` {
					t.Errorf("unexpected request: %+v %s", req, req.Args)
				}
				ack := func() error { return writeResult(ctx, conn, req.MessageID, nil) }
				event := func() error {
					return wsjson.Write(ctx, conn, map[string]any{"event": "node_removed", "data": n.NodeID})
				}
				first, second := ack, event
				if eventFirst {
					first, second = event, ack
				}
				if err := first(); err != nil {
					return err
				}
				close(firstFrame)
				select {
				case <-release:
					return second()
				case <-ctx.Done():
					return ctx.Err()
				}
			})
			c, _, _ := runClient(t, address)
			waitInventory(t, c, func(i api.Inventory, err error) bool { return err == nil && len(i.Devices) == 2 })
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			events, err := c.Watch(ctx, "")
			if err != nil {
				t.Fatal(err)
			}
			<-events // initial snapshot
			finished := make(chan error, 1)
			go func() {
				result, err := c.Remove(ctx, n.NodeID)
				if err == nil && (result.NodeID != n.NodeID || result.ConfirmedAt.IsZero()) {
					t.Errorf("invalid result: %+v", result)
				}
				finished <- err
			}()
			select {
			case <-firstFrame:
			case <-ctx.Done():
				t.Fatal("no remove_node request")
			}
			if !eventFirst {
				if _, err := c.Inspect(ctx, string(n.NodeID)); err != nil {
					t.Fatal("removed node before subscription confirmation:", err)
				}
				if _, err := c.Remove(ctx, n.NodeID); !errors.Is(err, api.ErrBusy) {
					t.Fatal("duplicate remove was accepted:", err)
				}
				select {
				case err := <-finished:
					t.Fatal("ack alone completed removal:", err)
				default:
				}
			}
			close(release)
			if err := <-finished; err != nil {
				t.Fatal(err)
			}
			select {
			case observed := <-events:
				if observed.Type != "node_removed" || observed.NodeID != n.NodeID {
					t.Fatalf("wrong removal event: %+v", observed)
				}
			case <-ctx.Done():
				t.Fatal("no removal event")
			}
			inv, err := c.Inventory(ctx)
			if err != nil || len(inv.Devices) != 1 || inv.Devices[0].NodeID != other.NodeID {
				t.Fatalf("unexpected remaining inventory: %+v %v", inv, err)
			}
			if _, err := c.Remove(ctx, n.NodeID); !errors.Is(err, api.ErrNotFound) {
				t.Fatal("absent node was not rejected:", err)
			}
		})
	}
}

func TestRemovalWithoutConfirmationIsNotReplayed(t *testing.T) {
	for _, mode := range []string{"no event", "disconnect"} {
		t.Run(mode, func(t *testing.T) {
			n := fixtureNode(t, "42", "Lamp")
			requests := make(chan string, 8)
			address := removalPeer(t, []node{n}, func(ctx context.Context, conn *websocket.Conn, req testRequest) error {
				requests <- req.Command
				if req.Command == "remove_node" && mode == "disconnect" {
					return errors.New("simulated disconnect")
				}
				if req.Command == "server_info" {
					return writeResult(ctx, conn, req.MessageID, testInfo())
				}
				return writeResult(ctx, conn, req.MessageID, nil)
			})
			c, _, _ := runClient(t, address)
			waitInventory(t, c, func(i api.Inventory, err error) bool { return err == nil && len(i.Devices) == 1 })
			ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
			defer cancel()
			if _, err := c.Remove(ctx, n.NodeID); !errors.Is(err, api.ErrRemovalUnknown) {
				t.Fatal("unconfirmed removal should be uncertain:", err)
			}
			waitInventory(t, c, func(i api.Inventory, err error) bool { return err == nil && len(i.Devices) == 1 })
			if _, err := c.ServerInfo(context.Background()); err != nil {
				t.Fatal("shared session did not recover:", err)
			}
			if first, next := <-requests, <-requests; first != "remove_node" || next != "server_info" {
				t.Fatalf("unexpected command sequence: %s %s", first, next)
			}
		})
	}
}

func removalPeer(t *testing.T, nodes []node, handle func(context.Context, *websocket.Conn, testRequest) error) string {
	t.Helper()
	return peer(t, func(ctx context.Context, conn *websocket.Conn) {
		if wsjson.Write(ctx, conn, testInfo()) != nil {
			return
		}
		for {
			var req testRequest
			if wsjson.Read(ctx, conn, &req) != nil {
				return
			}
			if req.Command == "start_listening" {
				if writeResult(ctx, conn, req.MessageID, nodes) != nil {
					return
				}
			} else if handle(ctx, conn, req) != nil {
				return
			}
		}
	})
}
