package client_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/tyro668/avora/internal/lmbp/client"
	"github.com/tyro668/avora/internal/lmbp/gateway"
)

// Receiving the completed HTTP answer does not imply the device has seen
// its ACK. Withhold actual WebSocket ACKs on a loopback gateway.
func TestDrainWebSocketDelivery(t *testing.T) {
	for _, mode := range []string{"ack", "disconnect"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			gw := newGWCfg(t, ctx, func(c *gateway.Config) { c.CoreOnly = true })
			id := gw.id
			proxy := newAckProxy(t, id.GatewayURL)
			id.GatewayURL = proxy.srv.URL
			gate := new(client.DrainGate)
			c, err := client.New(client.Config{Executor: chunkExec{}, Drain: gate}, id)
			if err != nil {
				t.Fatal(err)
			}
			ready, done := make(chan error, 1), make(chan struct{})
			go func() { defer close(done); _ = c.Run(ctx, ready) }()
			defer func() { cancel(); <-done }()
			select {
			case err := <-ready:
				if err != nil {
					t.Fatal(err)
				}
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			answer := gw.call("POST", "/v1/chat/completions", map[string]any{"model": id.DeviceID + "/m", "messages": []map[string]string{{"role": "user", "content": "ping"}}})
			if !strings.Contains(answer, `"content":"abc"`) {
				t.Fatal(answer)
			}
			failed := gate.Begin()
			if a, p, ok := gate.Check(true); a != 0 || p != 1 || !ok {
				t.Fatalf("held ACK: %d %d %t", a, p, ok)
			}
			if mode == "disconnect" {
				c.Disconnect()
				select {
				case <-failed:
				case <-ctx.Done():
					t.Fatal("missing disconnect")
				}
				if _, _, ok := gate.Check(true); ok {
					t.Fatal("disconnect made drain safe")
				}
				gate.Cancel()
				return
			}
			proxy.release()
			for {
				a, p, ok := gate.Check(true)
				if !ok || ctx.Err() != nil {
					t.Fatalf("ACK not settled: %d %d %t", a, p, ok)
				}
				if a+p == 0 {
					return
				}
				time.Sleep(5 * time.Millisecond)
			}
		})
	}
}
