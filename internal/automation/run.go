package automation

import (
	"context"
	"sync"

	"github.com/andrewhowdencom/matterctl/internal/api"
)

// Executor confirms one command. Uncertain actions are never retried.
type Executor interface {
	Execute(context.Context, Action) error
}

type target struct {
	node     api.NodeID
	endpoint uint16
}

// The event reader is the sole producer. Bound backlogs independently so a
// stalled target can neither block the stream nor accumulate unlimited work.
type dispatch struct {
	queues  map[target]chan func()
	workers sync.WaitGroup
}

func (d *dispatch) submit(key target, work func()) bool {
	queue := d.queues[key]
	if queue == nil {
		queue = make(chan func(), 32)
		d.queues[key] = queue
		d.workers.Go(func() {
			for run := range queue {
				run()
			}
		})
	}
	select {
	case queue <- work:
		return true
	default:
		return false
	}
}

func (d *dispatch) close() {
	for _, queue := range d.queues {
		close(queue)
	}
	d.workers.Wait()
}
