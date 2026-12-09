package matter

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/andrewhowdencom/matterctl/internal/api"
)

type pendingRemoval struct {
	session  *session
	observed chan time.Time
}

func (c *Client) Remove(ctx context.Context, id api.NodeID) (api.RemovalResult, error) {
	if err := ctx.Err(); err != nil {
		return api.RemovalResult{}, err
	}
	if canonical, err := api.ParseNodeID(string(id)); err != nil || canonical != id {
		return api.RemovalResult{}, api.ErrInvalidRequest
	}
	ctx, cancel := context.WithTimeout(ctx, api.RemovalTimeout)
	defer cancel()
	c.mu.Lock()
	s := c.current
	if s == nil || !c.ready {
		c.mu.Unlock()
		return api.RemovalResult{}, api.ErrUnavailable
	}
	if _, ok := c.nodes[id]; !ok {
		c.mu.Unlock()
		return api.RemovalResult{}, api.ErrNotFound
	}
	if _, ok := c.removals[id]; ok {
		c.mu.Unlock()
		return api.RemovalResult{}, api.ErrBusy
	}
	observed := make(chan time.Time, 1)
	c.removals[id] = pendingRemoval{session: s, observed: observed}
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		delete(c.removals, id)
		c.mu.Unlock()
	}()

	// Matter Server tries to remove its fabric and can fall back to removing its
	// own record. The reply does not say which happened. Only the subscription
	// updates the inventory; do not make a local deletion on acknowledgement.
	args := struct {
		NodeID json.Number `json:"node_id"`
	}{json.Number(id)}
	var reply json.RawMessage
	err := c.callOnSessionWithTimeout(ctx, "remove_node", args, &reply, api.RemovalTimeout, s)
	if err == nil && string(reply) != "null" {
		err = errors.New("invalid Matter Server removal response")
	}
	if err == nil {
		select {
		case at := <-observed:
			return api.RemovalResult{NodeID: id, ConfirmedAt: at}, nil
		case <-s.done:
			err = api.ErrUnavailable
		case <-ctx.Done():
			err = ctx.Err()
		}
	}
	// The event may precede the reply (or the reply may have been lost).
	select {
	case at := <-observed:
		return api.RemovalResult{NodeID: id, ConfirmedAt: at}, nil
	default:
	}
	var remote remoteError
	if errors.As(err, &remote) {
		switch remote.code {
		case 5: // NodeNotExists
			return api.RemovalResult{}, api.ErrNotFound
		case 8, 9: // InvalidArguments, InvalidCommand
			return api.RemovalResult{}, errors.Join(api.ErrRemovalRejected, err)
		}
	}
	return api.RemovalResult{}, errors.Join(api.ErrRemovalUnknown, err)
}

// The session's reader is authoritative. Only a removal from the same session
// can confirm a request, even if a reconnect has already begun.
func (c *Client) observeRemovalLocked(id api.NodeID, at time.Time) {
	if pending, ok := c.removals[id]; ok && pending.session == c.current {
		select {
		case pending.observed <- at:
		default:
		}
	}
}
