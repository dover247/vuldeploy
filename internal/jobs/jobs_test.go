package jobs

import (
	"context"
	"errors"
	"testing"
	"time"
)

func wait(t *testing.T, r *Runner, id int64) Job {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		j, _, _ := r.Get(id, 0)
		if j.Status != Queued && j.Status != Running {
			return j
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("job did not finish")
	return Job{}
}

func TestStatuses(t *testing.T) {
	r := NewRunner(2)
	ok, _ := r.Submit(1, "u", "ok", func(ctx context.Context, out *Output) error { out.Printf("hello %d", 1); return nil })
	bad, _ := r.Submit(1, "u", "bad", func(ctx context.Context, out *Output) error { return errors.New("boom") })
	panics, _ := r.Submit(2, "v", "panic", func(ctx context.Context, out *Output) error { panic("oops") })
	if j := wait(t, r, ok.ID); j.Status != Done {
		t.Errorf("ok job: %s", j.Status)
	}
	if _, lines, _ := r.Get(ok.ID, 0); len(lines) == 0 || lines[0] != "hello 1" {
		t.Errorf("output = %v", lines)
	}
	if j := wait(t, r, bad.ID); j.Status != Failed || j.Error != "boom" {
		t.Errorf("bad job: %+v", j)
	}
	if j := wait(t, r, panics.ID); j.Status != Failed {
		t.Errorf("panicking job: %+v", j)
	}
	if n := len(r.List(1)); n != 2 {
		t.Errorf("List(1) = %d jobs", n)
	}
}

func TestCancel(t *testing.T) {
	r := NewRunner(1)
	started := make(chan struct{})
	j, _ := r.Submit(1, "u", "slow", func(ctx context.Context, out *Output) error {
		close(started)
		<-ctx.Done()
		return ctx.Err()
	})
	queued, _ := r.Submit(1, "u", "queued", func(ctx context.Context, out *Output) error { return nil })
	<-started
	if !r.Cancel(queued.ID) || !r.Cancel(j.ID) {
		t.Fatal("cancel refused")
	}
	if got := wait(t, r, j.ID); got.Status != Cancelled {
		t.Errorf("running job: %s", got.Status)
	}
	if got := wait(t, r, queued.ID); got.Status != Cancelled {
		t.Errorf("queued job: %s", got.Status)
	}
}

func TestOneJobPerUserAtATime(t *testing.T) {
	r := NewRunner(4)
	running := make(chan int, 10)
	release := make(chan struct{})
	fn := func(ctx context.Context, out *Output) error { running <- 1; <-release; return nil }
	a, _ := r.Submit(1, "u", "a", fn)
	b, _ := r.Submit(1, "u", "b", fn)
	<-running
	select {
	case <-running:
		t.Fatal("two jobs of one user ran at once")
	case <-time.After(150 * time.Millisecond):
	}
	close(release)
	wait(t, r, a.ID)
	wait(t, r, b.ID)
}
