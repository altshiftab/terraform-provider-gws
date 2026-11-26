package provider

import (
	"context"
	"time"
)

// Google's directory is eventually consistent: a group answers members.insert and the Groups
// Settings API with 404 for a while after groups.insert has returned, and Google's guide asks a
// client to wait a minute before adding members to a new group. Terraform applies a member or
// settings right after the group they depend on, so a 404 there is waited out rather than reported.
const (
	consistencyWait     = 90 * time.Second
	consistencyInterval = 2 * time.Second
)

// awaitConsistent runs call until it does not fail with a 404, the context ends, or consistencyWait
// has passed, waiting between attempts a little longer each time.
func awaitConsistent(ctx context.Context, call func() error) error {
	return awaitConsistentFor(ctx, consistencyWait, consistencyInterval, call)
}

func awaitConsistentFor(ctx context.Context, wait time.Duration, interval time.Duration, call func() error) error {
	deadline := time.Now().Add(wait)
	for {
		err := call()
		if err == nil || !isNotFound(err) || time.Now().Add(interval).After(deadline) {
			return err
		}

		select {
		case <-ctx.Done():
			return err
		case <-time.After(interval):
		}
		interval += interval / 2
	}
}
