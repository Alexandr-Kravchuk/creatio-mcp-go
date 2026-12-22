package creatio

// How clio's page tools talk to one environment: a call at a time, and without a time limit on a request.

import (
	"context"
	"encoding/json"
	"sync"
	"time"
)

// pageCallTimeout stands for "no limit": clio's page commands send every request with Timeout.Infinite. A limit
// here is not harmless. A lookup of the page in its design package that ran out of time reads as "the package
// has no such schema", and the save then creates a second replacing schema next to the first; a save cut off
// early may still land. The caller's cancellation ends a request as before.
const pageCallTimeout = 24 * time.Hour

// pageQueues has a one-place channel per connection; see InPageQueue.
var pageQueues sync.Map

// InPageQueue runs work when no other page call of the same environment and account is running: clio's
// ExecuteUnderTenantLock. Two saves of a page that its design package does not own yet would both find no schema
// there and create one each. err is the caller's cancellation while waiting; work has not run then.
func (c *Client) InPageQueue(ctx context.Context, work func()) error {
	queue, _ := pageQueues.LoadOrStore(c.config, make(chan struct{}, 1))
	place := queue.(chan struct{})
	select {
	case place <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	}
	defer func() { <-place }()
	work()
	return nil
}

// pageRows is selectRows for the page commands.
func (c *Client) pageRows(ctx context.Context, query any) ([]map[string]json.RawMessage, error) {
	return c.selectRowsWithin(ctx, query, pageCallTimeout)
}
