package jobs

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestFairness(t *testing.T) {
	r := NewRunner(2)
	release := make(chan struct{})
	block := func(ctx context.Context, out *Output) error { <-release; return nil }
	a1, _ := r.Submit(1, "a", "a1", block)
	for i := 0; i < 5; i++ { // a backlog
		_, _ = r.Submit(1, "a", "more", block)
	}
	started := make(chan struct{})
	b, _ := r.Submit(2, "b", "b1", func(ctx context.Context, out *Output) error { close(started); return nil })
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("user b waited behind user a's backlog")
	}
	if j, _, _ := r.Get(a1.ID, 0); j.Status != Running {
		t.Errorf("a1: %s", j.Status)
	}
	wait(t, r, b.ID)
	close(release)
}

func TestUserLimit(t *testing.T) {
	r := NewRunner(1)
	release := make(chan struct{})
	defer close(release)
	block := func(ctx context.Context, out *Output) error { <-release; return nil }
	for i := 0; i < 3; i++ {
		if _, err := r.Run(Spec{UserID: 1, User: "a", Title: "x", Limit: 3}, block); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := r.Run(Spec{UserID: 1, User: "a", Title: "x", Limit: 3}, block); !errors.Is(err, ErrUserLimit) {
		t.Errorf("4th job: %v", err)
	}
	if _, err := r.Run(Spec{UserID: 2, User: "b", Title: "x", Limit: 3}, block); err != nil {
		t.Errorf("another user: %v", err)
	}
	if _, err := r.Submit(1, "a", "no limit", block); err != nil {
		t.Errorf("no limit: %v", err)
	}
}

func TestCancelUser(t *testing.T) {
	r := NewRunner(2)
	started := make(chan struct{})
	running, _ := r.Submit(1, "a", "running", func(ctx context.Context, out *Output) error {
		close(started)
		<-ctx.Done()
		return ctx.Err()
	})
	queued, _ := r.Submit(1, "a", "queued", func(ctx context.Context, out *Output) error { return nil })
	other, _ := r.Submit(2, "b", "other", func(ctx context.Context, out *Output) error { return nil })
	<-started
	if n := r.CancelUser(1); n != 2 {
		t.Errorf("cancelled %d jobs, want 2", n)
	}
	for _, id := range []int64{running.ID, queued.ID} {
		if j := wait(t, r, id); j.Status != Cancelled {
			t.Errorf("job %d: %s", id, j.Status)
		}
	}
	if j := wait(t, r, other.ID); j.Status != Done {
		t.Errorf("other user's job: %s", j.Status)
	}
	if n := r.Active(1); n != 0 {
		t.Errorf("user still has %d active job(s)", n)
	}
}

func TestOutputFilter(t *testing.T) {
	o := &Output{}
	o.SetFilter(func(l string) string {
		if l == "secret" {
			return ""
		}
		return "[" + l + "]"
	})
	o.Printf("a")
	o.Printf("secret")
	_, _ = o.Write([]byte("b"))
	o.flush()
	if lines, _ := o.Since(0); len(lines) != 2 || lines[0] != "[a]" || lines[1] != "[b]" {
		t.Errorf("lines = %q", lines)
	}
}
