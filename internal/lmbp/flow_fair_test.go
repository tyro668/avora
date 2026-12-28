package lmbp

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestIndependentTaskWindow(t *testing.T) {
	o := NewOutbox()
	defer o.Close()
	o.SetFlow(&Flow{TaskWindow: 262144, ConnWindow: 1048576})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	send := func(id string, n int) error {
		body, _ := json.Marshal(TaskDelta{Text: strings.Repeat("a", n)})
		_, err := o.Send(ctx, Envelope{TaskID: id, Type: TypeTaskDelta, Data: body})
		return err
	}
	if err := send("a", 150000); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 2)
	for i, size := range []int{150000, 1} {
		go func() { done <- send("a", size) }()
		for o.Waiting() < i+1 && ctx.Err() == nil {
			time.Sleep(time.Millisecond)
		}
	}
	if err := send("b", 1); err != nil {
		t.Fatal(err)
	}
	if o.LastSeq("a") != 1 || o.LastSeq("b") != 1 {
		t.Fatal("expected B but not A2 or A3")
	}
	o.Ack("a", 1)
	for range 2 {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	if o.LastSeq("a") != 3 {
		t.Fatal("lost queued frames")
	}
}
