package jobs

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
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

// An admin action on another account runs in its own lane: it does not wait
// behind the admin's own jobs, and an urgent one goes before older ones.
func TestSystemLane(t *testing.T) {
	r2 := NewRunner(2)
	defer r2.Close(context.Background())
	release2 := make(chan struct{})
	busy := make(chan struct{})
	_, _ = r2.Submit(1, "boss", "long pull", func(ctx context.Context, out *Output) error { close(busy); <-release2; return nil })
	<-busy
	if !r2.Running(1) {
		t.Error("Running(1) = false while the admin's job runs")
	}
	_, _ = r2.Submit(1, "boss", "queued behind the pull", func(ctx context.Context, out *Output) error { return nil })
	stop, err := r2.Run(Spec{UserID: 1, User: "boss", Title: "stop the labs of amy", Lane: SystemLane(2), Urgent: true},
		func(ctx context.Context, out *Output) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	if j := wait(t, r2, stop.ID); j.Status != Done {
		t.Errorf("system job: %s", j.Status)
	}
	close(release2)

	// With every worker busy, the urgent job is the next one to run.
	r3 := NewRunner(1)
	defer r3.Close(context.Background())
	release3 := make(chan struct{})
	busy3 := make(chan struct{})
	_, _ = r3.Submit(3, "c", "busy", func(ctx context.Context, out *Output) error { close(busy3); <-release3; return nil })
	<-busy3
	var order []string
	var mu sync.Mutex
	record := func(name string) Func {
		return func(ctx context.Context, out *Output) error {
			mu.Lock()
			order = append(order, name)
			mu.Unlock()
			return nil
		}
	}
	first, _ := r3.Submit(4, "d", "older", record("older"))
	urgent, _ := r3.Run(Spec{UserID: 1, User: "boss", Title: "contain", Lane: SystemLane(2), Urgent: true}, record("urgent"))
	close(release3)
	wait(t, r3, first.ID)
	wait(t, r3, urgent.ID)
	if len(order) != 2 || order[0] != "urgent" {
		t.Errorf("order = %v, want the urgent job first", order)
	}
}

func TestClose(t *testing.T) {
	r := NewRunner(2)
	var finished atomic.Int32
	r.OnFinish = func(*Job) { finished.Add(1) }
	started := make(chan struct{})
	running, _ := r.Submit(1, "a", "running", func(ctx context.Context, out *Output) error {
		close(started)
		<-ctx.Done()
		time.Sleep(50 * time.Millisecond) // bookkeeping after the cancel
		return ctx.Err()
	})
	queued, _ := r.Submit(1, "a", "queued", func(ctx context.Context, out *Output) error { return nil })
	<-started
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := r.Close(ctx); err != nil {
		t.Fatal(err)
	}
	if finished.Load() != 1 {
		t.Errorf("OnFinish ran %d times before Close returned, want 1", finished.Load())
	}
	for _, id := range []int64{running.ID, queued.ID} {
		if j, _, _ := r.Get(id, 0); j.Status != Cancelled {
			t.Errorf("job %d: %s", id, j.Status)
		}
	}
	if _, err := r.Submit(1, "a", "late", func(ctx context.Context, out *Output) error { return nil }); !errors.Is(err, ErrClosed) {
		t.Errorf("Submit after Close: %v", err)
	}
	if err := r.Close(ctx); err != nil {
		t.Errorf("second Close: %v", err)
	}

	// A job that ignores the cancel does not hold Close past its deadline.
	r = NewRunner(1)
	hang := make(chan struct{})
	defer close(hang)
	started = make(chan struct{})
	_, _ = r.Submit(1, "a", "stuck", func(ctx context.Context, out *Output) error { close(started); <-hang; return nil })
	<-started
	short, cancel2 := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel2()
	if err := r.Close(short); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("Close with a stuck job: %v", err)
	}
}
