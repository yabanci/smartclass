package notification_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"smartclass/internal/notification"
	"smartclass/internal/notification/notificationtest"
	"smartclass/internal/realtime"
)

// blockingPusher blocks until unblocked, recording the ctx state during Send.
type blockingPusher struct {
	// ready is closed when Send is entered so the test can cancel the parent ctx.
	ready chan struct{}
	// unblock is closed by the test to let Send complete.
	unblock chan struct{}
	// ctxErrWhileRunning holds ctx.Err() sampled while Send is still executing.
	ctxErrMu          sync.Mutex
	ctxErrWhileRunning error
}

func newBlockingPusher() *blockingPusher {
	return &blockingPusher{
		ready:   make(chan struct{}),
		unblock: make(chan struct{}),
	}
}

func (p *blockingPusher) Send(ctx context.Context, _ uuid.UUID, _ notification.PushPayload) error {
	close(p.ready) // signal: we are inside Send
	<-p.unblock    // wait until the test tells us to proceed

	// Sample ctx.Err() while still inside Send (before sendPush's defer cancel runs).
	p.ctxErrMu.Lock()
	p.ctxErrWhileRunning = ctx.Err()
	p.ctxErrMu.Unlock()
	return nil
}

func (p *blockingPusher) errWhileRunning() error {
	p.ctxErrMu.Lock()
	defer p.ctxErrMu.Unlock()
	return p.ctxErrWhileRunning
}

// TestSendPush_SurvivesParentCancellation verifies that cancelling the HTTP
// request context does not abort the FCM goroutine. Without
// context.WithoutCancel, the goroutine's context would be cancelled the
// instant ServeHTTP returns, making every push silently fail.
func TestSendPush_SurvivesParentCancellation(t *testing.T) {
	pusher := newBlockingPusher()
	repo := notificationtest.NewMemRepo()
	svc := notification.NewService(repo, staticMembers{ids: nil}, realtime.Noop{}).
		WithPusher(pusher)

	parentCtx, cancel := context.WithCancel(context.Background())
	defer cancel()

	_, err := svc.CreateForUser(parentCtx, notification.Input{
		UserID:  uuid.New(),
		Type:    notification.TypeInfo,
		Title:   "t",
		Message: "m",
	})
	require.NoError(t, err)

	// Wait until the goroutine has entered Send.
	select {
	case <-pusher.ready:
	case <-time.After(2 * time.Second):
		t.Fatal("pusher.Send was never called — goroutine may have been blocked or skipped")
	}

	// Simulate the HTTP handler returning: cancel the request context.
	cancel()

	// Give the cancellation a moment to propagate through any derived contexts.
	time.Sleep(5 * time.Millisecond)

	// Now let Send complete and record the ctx.Err() sample.
	close(pusher.unblock)
	time.Sleep(20 * time.Millisecond)

	assert.NoError(t, pusher.errWhileRunning(),
		"pusher ctx must not be cancelled when HTTP request context is cancelled; "+
			"use context.WithoutCancel to detach from the request lifetime")
}
