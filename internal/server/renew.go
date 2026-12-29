package server

import (
	"context"
	"crypto/sha256"
	"sync"
	"time"

	"github.com/kybernate/dashboard/internal/auth"
)

// Timing of the renewals. Variables so that tests can shorten them.
var (
	renewTimeout = 15 * time.Second
	renewKeep    = time.Minute
)

// renewals renews every OIDC session once, even when several requests of a
// page need it at the same time: many providers accept a refresh token only
// once and end the session when it comes back. The result is kept for a
// moment for requests that were sent with the old cookie. It works within
// one replica of the dashboard.
type renewals struct {
	mu   sync.Mutex
	runs map[[sha256.Size]byte]*renewal
}

type renewal struct {
	done chan struct{}
	sess auth.Session
	err  error
}

func (rs *renewals) do(ctx context.Context, sess auth.Session, refresh func(context.Context, auth.Session) (auth.Session, error)) (auth.Session, error) {
	key := sha256.Sum256([]byte(sess.Refresh + "\x00" + sess.IDToken + "\x00" + sess.Until.String()))
	rs.mu.Lock()
	run, ok := rs.runs[key]
	if !ok {
		run = &renewal{done: make(chan struct{})}
		if rs.runs == nil {
			rs.runs = map[[sha256.Size]byte]*renewal{}
		}
		rs.runs[key] = run
		go func() {
			// Not bound to the request that came first: the others need the
			// result as well when its browser tab is gone.
			ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), renewTimeout)
			defer cancel()
			run.sess, run.err = refresh(ctx, sess)
			forget := func() {
				rs.mu.Lock()
				defer rs.mu.Unlock()
				delete(rs.runs, key)
			}
			if run.err != nil {
				forget() // the next request tries again
			} else {
				time.AfterFunc(renewKeep, forget)
			}
			close(run.done)
		}()
	}
	rs.mu.Unlock()
	select {
	case <-run.done:
		return run.sess, run.err
	case <-ctx.Done():
		return auth.Session{}, ctx.Err()
	}
}
