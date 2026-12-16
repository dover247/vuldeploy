// Package jobs runs long actions (deploy, reset, update ...) in the
// background and keeps their output for the web page.
package jobs

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"sync"
	"time"
)

// Limits.
const (
	MaxKept   = 200
	MaxLines  = 5000
	MaxQueued = 1000 // queued jobs of everyone
)

// Job states.
const (
	Queued    = "queued"
	Running   = "running"
	Done      = "done"
	Failed    = "failed"
	Cancelled = "cancelled"
)

// Errors of Run.
var (
	ErrQueueFull = errors.New("too many queued jobs; try again later")
	ErrUserLimit = errors.New("you have too many jobs queued; wait for them to finish")
	ErrClosed    = errors.New("the server is shutting down")
)

// Func is the work of a job. Output written to out is kept line by line.
type Func func(ctx context.Context, out *Output) error

// Job is one background action.
type Job struct {
	ID        int64      `json:"id"`
	UserID    int64      `json:"user_id"`
	User      string     `json:"user"`
	Title     string     `json:"title"`
	Status    string     `json:"status"`
	Error     string     `json:"error,omitempty"`
	Created   time.Time  `json:"created"`
	Started   *time.Time `json:"started,omitempty"`
	Finished  *time.Time `json:"finished,omitempty"`
	Lines     int        `json:"lines"`
	RequestID string     `json:"request_id,omitempty"`

	fn     Func
	out    *Output
	cancel context.CancelFunc
	lane   string
	urgent bool
}

// Output collects a job's lines; it is an io.Writer.
type Output struct {
	mu      sync.Mutex
	lines   []string
	partial []byte
	filter  func(string) string
}

// SetFilter changes every line written from now on; a line it turns into
// "" is dropped. It returns the previous filter (nil: none).
func (o *Output) SetFilter(f func(string) string) func(string) string {
	o.mu.Lock()
	defer o.mu.Unlock()
	old := o.filter
	o.filter = f
	return old
}

// Write splits text into lines.
func (o *Output) Write(p []byte) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	data := append(o.partial, p...)
	for {
		i := bytes.IndexAny(data, "\n\r")
		if i < 0 {
			break
		}
		o.add(string(data[:i]))
		data = data[i+1:]
	}
	o.partial = append([]byte(nil), data...)
	return len(p), nil
}

// add keeps one line; called with o.mu held.
func (o *Output) add(line string) {
	if line != "" && o.filter != nil {
		line = o.filter(line)
	}
	if line == "" {
		return
	}
	if len(o.lines) < MaxLines {
		o.lines = append(o.lines, line)
	} else if len(o.lines) == MaxLines {
		o.lines = append(o.lines, "... output truncated")
	}
}

// Printf writes one formatted line.
func (o *Output) Printf(format string, args ...any) {
	fmt.Fprintf(o, format+"\n", args...)
}

func (o *Output) flush() {
	o.mu.Lock()
	defer o.mu.Unlock()
	if len(o.partial) > 0 {
		o.add(string(o.partial))
	}
	o.partial = nil
}

// Since returns lines from index n and the total count.
func (o *Output) Since(n int) ([]string, int) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if n < 0 || n > len(o.lines) {
		n = len(o.lines)
	}
	return append([]string(nil), o.lines[n:]...), len(o.lines)
}

// Spec describes a job to run.
type Spec struct {
	UserID    int64
	User      string
	Title     string
	RequestID string
	Limit     int // most queued and running jobs of the user, 0 = no limit
	// Lane names the queue the job waits in: the jobs of one lane run one
	// at a time. "" is the user's own lane. Admin actions on another
	// account (such as containing it) use their own lane, so they do not
	// wait behind the admin's other jobs.
	Lane string
	// Urgent jobs are taken before every other queued job.
	Urgent bool
}

// SystemLane is a lane for admin actions on the account with this ID.
func SystemLane(targetID int64) string { return fmt.Sprintf("system:%d", targetID) }

func userLane(userID int64) string { return fmt.Sprintf("user:%d", userID) }

// Runner runs jobs: up to Workers at a time, one at a time per lane (by
// default, per user). A worker takes the oldest urgent job, else the oldest
// queued job, of a lane with nothing running, so one user's backlog never
// holds up everyone else.
type Runner struct {
	mu     sync.Mutex
	ready  *sync.Cond // a queued job may have become runnable
	jobs   []*Job
	byID   map[int64]*Job
	next   int64
	busy   map[string]bool // lanes with a running job
	queued int
	closed bool
	wg     sync.WaitGroup // workers
	// OnFinish is called after each job that ran (e.g. to refresh caches).
	OnFinish func(*Job)
}

// NewRunner starts a runner with the given number of workers.
func NewRunner(workers int) *Runner {
	r := &Runner{byID: map[int64]*Job{}, busy: map[string]bool{}}
	r.ready = sync.NewCond(&r.mu)
	for i := 0; i < max(1, workers); i++ {
		r.wg.Add(1)
		go r.work()
	}
	return r
}

// Close stops the runner: new jobs are refused, queued ones cancelled and
// running ones told to stop. It waits until the running jobs have returned
// (and OnFinish has run for them), or until ctx is done.
func (r *Runner) Close(ctx context.Context) error {
	r.mu.Lock()
	if !r.closed {
		r.closed = true
		for _, j := range r.jobs {
			r.cancelJob(j)
		}
		r.ready.Broadcast()
	}
	r.mu.Unlock()
	done := make(chan struct{})
	go func() {
		r.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Submit queues a job without a per-user limit.
func (r *Runner) Submit(userID int64, user, title string, fn Func) (*Job, error) {
	return r.Run(Spec{UserID: userID, User: user, Title: title}, fn)
}

// Run queues a job. It fails with ErrQueueFull or ErrUserLimit.
func (r *Runner) Run(spec Spec, fn Func) (*Job, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return nil, ErrClosed
	}
	if r.queued >= MaxQueued {
		return nil, ErrQueueFull
	}
	if spec.Limit > 0 && r.active(spec.UserID) >= spec.Limit {
		return nil, ErrUserLimit
	}
	r.next++
	job := &Job{ID: r.next, UserID: spec.UserID, User: spec.User, Title: spec.Title, Status: Queued,
		Created: time.Now().UTC(), RequestID: spec.RequestID, fn: fn, out: &Output{},
		lane: spec.Lane, urgent: spec.Urgent}
	if job.lane == "" {
		job.lane = userLane(spec.UserID)
	}
	r.jobs = append(r.jobs, job)
	r.byID[job.ID] = job
	r.queued++
	r.trim()
	r.ready.Broadcast()
	return job, nil
}

func (r *Runner) trim() {
	for len(r.jobs) > MaxKept {
		oldest := r.jobs[0]
		if oldest.Status == Queued || oldest.Status == Running {
			return
		}
		delete(r.byID, oldest.ID)
		r.jobs = r.jobs[1:]
	}
}

// take waits for the oldest urgent, else oldest, queued job of a lane with
// nothing running. It returns nil once the runner is closed. Called with
// r.mu held.
func (r *Runner) take() *Job {
	for !r.closed {
		var next *Job
		for _, j := range r.jobs {
			if j.Status == Queued && !r.busy[j.lane] && (next == nil || j.urgent && !next.urgent) {
				next = j
			}
		}
		if next != nil {
			return next
		}
		r.ready.Wait()
	}
	return nil
}

func (r *Runner) work() {
	defer r.wg.Done()
	for {
		r.mu.Lock()
		job := r.take()
		if job == nil {
			r.mu.Unlock()
			return
		}
		ctx, cancel := context.WithCancel(context.Background())
		job.cancel = cancel
		job.Status = Running
		t := time.Now().UTC()
		job.Started = &t
		r.busy[job.lane] = true
		r.queued--
		r.mu.Unlock()

		err := safeRun(ctx, job)
		status := Done
		switch {
		case ctx.Err() != nil: // Cancel was called while it ran
			status = Cancelled
		case err != nil:
			status = Failed
		}
		cancel()
		r.finish(job, status, err)
		r.mu.Lock()
		delete(r.busy, job.lane)
		r.ready.Broadcast() // the lane's next job may run now
		r.mu.Unlock()
	}
}

func safeRun(ctx context.Context, job *Job) (err error) {
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("internal error: %v", p)
		}
	}()
	return job.fn(ctx, job.out)
}

func (r *Runner) finish(job *Job, status string, err error) {
	job.out.flush()
	if err != nil && status != Cancelled {
		job.out.Printf("error: %v", err)
	}
	r.mu.Lock()
	job.Status = status
	if err != nil {
		job.Error = err.Error()
	}
	t := time.Now().UTC()
	job.Finished = &t
	r.mu.Unlock()
	if r.OnFinish != nil {
		r.OnFinish(job)
	}
}

func (r *Runner) snapshot(j *Job) Job {
	_, n := j.out.Since(0)
	c := *j
	c.Lines = n
	return c
}

// List returns jobs, newest first; userID 0 means everyone's.
func (r *Runner) List(userID int64) []Job {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := []Job{}
	for i := len(r.jobs) - 1; i >= 0; i-- {
		if userID == 0 || r.jobs[i].UserID == userID {
			out = append(out, r.snapshot(r.jobs[i]))
		}
	}
	return out
}

// Get returns a job and its output from line n.
func (r *Runner) Get(id int64, n int) (Job, []string, bool) {
	r.mu.Lock()
	j := r.byID[id]
	if j == nil {
		r.mu.Unlock()
		return Job{}, nil, false
	}
	c := r.snapshot(j)
	r.mu.Unlock()
	lines, _ := j.out.Since(n)
	return c, lines, true
}

// cancelJob stops a queued or running job; called with r.mu held.
func (r *Runner) cancelJob(j *Job) bool {
	switch j.Status {
	case Queued:
		j.Status = Cancelled
		t := time.Now().UTC()
		j.Finished = &t
		r.queued--
		return true
	case Running:
		j.cancel()
		return true
	}
	return false
}

// Cancel stops a queued or running job.
func (r *Runner) Cancel(id int64) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	j := r.byID[id]
	if j == nil {
		return false
	}
	r.cancelJob(j)
	return true
}

// CancelUser stops every queued and running job of a user and returns how
// many there were.
func (r *Runner) CancelUser(userID int64) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := 0
	for _, j := range r.jobs {
		if j.UserID == userID && r.cancelJob(j) {
			n++
		}
	}
	return n
}

// Running reports whether a user has a job running.
func (r *Runner) Running(userID int64) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, j := range r.jobs {
		if j.UserID == userID && j.Status == Running {
			return true
		}
	}
	return false
}

// Active counts queued and running jobs of a user (0 = all).
func (r *Runner) Active(userID int64) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.active(userID)
}

func (r *Runner) active(userID int64) int {
	n := 0
	for _, j := range r.jobs {
		if (userID == 0 || j.UserID == userID) && (j.Status == Queued || j.Status == Running) {
			n++
		}
	}
	return n
}
