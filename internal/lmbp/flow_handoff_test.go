package lmbp

import (
	"context"
	"testing"
)

func TestOutboxForgetTracksWriterHandoff(t *testing.T) {
	o := NewOutbox()
	send := func(id string) {
		t.Helper()
		if _, err := o.Send(context.Background(), Envelope{Type: TypeTaskRun, TaskID: id}); err != nil {
			t.Fatal(err)
		}
	}
	send("unsent")
	if o.Forget("unsent") {
		t.Error("local queue is not a handoff")
	}
	gen := o.AttachOwned(func([]byte) error { return nil })
	send("sent")
	o.Ack("sent", 1)
	o.Detach(gen)
	if !o.Forget("sent") {
		t.Error("ack or detach lost the handoff")
	}
}
