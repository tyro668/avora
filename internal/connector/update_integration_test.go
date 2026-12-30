package connector_test

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/tyro668/avora/internal/connector"
	"github.com/tyro668/avora/internal/lmbp"
	"github.com/tyro668/avora/mock/fakemodel"
)

func TestUpdateTwoGatewaysResumeAfterCancel(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	model := httptest.NewServer((&fakemodel.Server{Models: []string{"m"}}).Handler())
	defer model.Close()
	a, b := newSaaS(t, ctx, "acme"), newSaaS(t, ctx, "beta")
	x, err := connector.New(connector.Config{Adapters: []connector.AdapterConfig{{ID: "lm", Type: "openai_compatible", BaseURL: model.URL, Models: []string{"m"}, APIKey: "test", Enabled: true, SkipModelProbe: true}}})
	if err != nil {
		t.Fatal(err)
	}
	defer x.Shutdown()
	for id, s := range map[string]*saas{"a": a, "b": b} {
		if err := x.AddLink(connector.LinkConfig{ID: id, Identity: s.id, Policy: &connector.Policy{Allow: []string{"lm/*"}}}); err != nil {
			t.Fatal(err)
		}
	}
	x.Start(ctx)
	a.waitModels(t, ctx, "lm/m")
	b.waitModels(t, ctx, "lm/m")
	if _, err := x.BeginUpdate(); err != nil {
		t.Fatal(err)
	}
	for _, s := range []*saas{a, b} {
		if code, body := s.chat(t, ctx, "lm/m"); code == 200 || !strings.Contains(body, lmbp.ErrDeviceBusy) {
			t.Fatalf("busy: %d %s", code, body)
		}
	}
	for {
		status, err := x.CheckUpdate(false)
		if err != nil || ctx.Err() != nil {
			t.Fatalf("rejection unsettled: %+v %v", status, err)
		}
		if status.Ready {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	x.CancelUpdate()
	for _, s := range []*saas{a, b} {
		if code, body := s.chat(t, ctx, "lm/m"); code != 200 || !strings.Contains(body, "ping") {
			t.Fatalf("after cancel: %d %s", code, body)
		}
	}
}
