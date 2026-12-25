package export

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/hauph/camera/backend/internal/events/eventstest"
)

func TestFinishedJobNotifiesOwner(t *testing.T) {
	ctx := context.Background()
	pool := newPool(t)
	e := pgEnvOn(t, pool)
	in := e.image()
	sub := eventstest.Watch(t, pool.Config().ConnConfig, in.SessionID)
	claim := func() Job {
		t.Helper()
		if _, err := e.Enqueue(ctx, []Job{in}); err != nil {
			t.Fatal(err)
		}
		j, ok, err := e.Claim(ctx)
		if err != nil || !ok {
			t.Fatalf("Claim: %v %v", ok, err)
		}
		return j
	}

	j := claim()
	if err := e.Heartbeat(ctx, j); err != nil {
		t.Fatal(err)
	}
	eventstest.Quiet(t, sub)
	if err := e.Complete(ctx, j, json.RawMessage(`{}`)); err != nil {
		t.Fatal(err)
	}
	if p := eventstest.Next(t, sub); !p.Job {
		t.Errorf("xong: %+v", p)
	}
	if err := e.Complete(ctx, j, json.RawMessage(`{}`)); !errors.Is(err, ErrLostClaim) {
		t.Fatalf("vé cũ: %v", err)
	}
	eventstest.Quiet(t, sub)
	if err := e.Fail(ctx, claim(), "hỏng"); err != nil {
		t.Fatal(err)
	}
	if p := eventstest.Next(t, sub); !p.Job {
		t.Errorf("hỏng: %+v", p)
	}
}
