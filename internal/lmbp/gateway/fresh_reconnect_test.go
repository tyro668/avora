package gateway

import (
	"testing"
	"time"

	"github.com/tyro668/avora/internal/lmbp"
)

// Use the existing official loopback test rig. Neither hello resumes the other.
func TestReviewFreshReconnect(t *testing.T) {
	for _, mode := range []string{"drained", "overlap"} {
		t.Run(mode, func(t *testing.T) {
			r := newRig(t, lmbp.Flow{TaskWindow: lmbp.DefaultTaskWindow, ConnWindow: lmbp.DefaultConnWindow}, 0, time.Millisecond)
			r.stop()
			<-r.done
			welcome := func(c *rawConn) {
				t.Helper()
				select {
				case f, ok := <-c.frames:
					if !ok || f.Type != lmbp.TypeWelcome {
						t.Fatal("missing welcome")
					}
				case <-time.After(2 * time.Second):
					t.Fatal("welcome timeout")
				}
			}
			a := r.rawHello(t, "")
			welcome(a)
			if mode == "drained" {
				a.c.Close()
				for range a.frames {
				}
				time.Sleep(130 * time.Millisecond)
			}
			b := r.rawHello(t, "")
			welcome(b)
			select {
			case <-time.After(260 * time.Millisecond):
			case f, ok := <-b.frames:
				if !ok {
					t.Fatal("second connection closed after welcome")
				}
				t.Log("post-welcome frame:", f.Type)
			}
			r.g.mu.Lock()
			d := r.g.devs[r.devID]
			r.g.mu.Unlock()
			if d == nil {
				t.Fatal("second connection evicted")
			}
			d.mu.Lock()
			ready := d.ready && d.conn != nil && !d.dropped
			d.mu.Unlock()
			if !ready {
				t.Fatal("not routable")
			}
		})
	}
}
func TestResumeWithLaggingSubscribers(t *testing.T) {
	task := gtask{acked: 3, persisted: 10}
	if task.resumePosition() != 3 {
		t.Fatal("resume over-acked")
	}
	task.persisted = 2
	if task.resumePosition() != 2 {
		t.Fatal("resume acknowledged unpersisted event")
	}
}
