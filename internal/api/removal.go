package api

import (
	"context"
	"errors"
	"time"
)

const (
	RemovalPath    = DevicesPath + "/{node_id}"
	RemovalTimeout = time.Minute
)

var (
	ErrRemovalUnknown  = errors.New("could not confirm removal; check the device list before trying again")
	ErrRemovalRejected = errors.New("upstream rejected the removal command")
)

type RemovalResult struct {
	NodeID      NodeID    `json:"node_id"`
	ConfirmedAt time.Time `json:"confirmed_at"`
}

type RemovalSource interface {
	Remove(context.Context, NodeID) (RemovalResult, error)
}
