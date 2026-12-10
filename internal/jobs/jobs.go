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
	MaxKept  = 200
	MaxLines = 5000
)

// Job states.
const (
	Queued    = "queued"
	Running   = "running"
	Done      = "done"
	Failed    = "failed"
	Cancelled = "cancelled"
)

// Func is the work of a job. Output written to out is kept line by line.
type Func func(ctx context.Context, out *Output) error

// Job is one background action.
type Job struct {
	ID       int64      `json:"id"`
	UserID   int64      `json:"user_id"`
	User     string     `json:"user"`
	Title    string     `json:"title"`
	Status   string     `json:"status"`
	Error    string     `json:"error,omitempty"`
	Created  time.Time  `json:"created"`
	Started  *time.Time `json:"started,omitempty"`
	Finished *time.Time `json:"finished,omitempty"`
	Lines    int        `json:"lines"`

	fn     Func
	out    *Output
	cancel context.CancelFunc
}

// Output collects a job's lines; it is an io.Writer.
type Output struct {
	mu      sync.Mutex
	lines   []string
	partial []byte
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
		line := string(data[:i])
		data = data[i+1:]
		if line == "" {
			continue
		}
		if len(o.lines) < MaxLines {
			o.lines = append(o.lines, line)
		} else if len(o.lines) == MaxLines {
			o.lines = append(o.lines, "... output truncated")
		}
	}
	o.partial = append([]byte(nil), data...)
	return len(p), nil
}

// Printf writes one formatted line.
func (o *Output) Printf(format string, args ...any) {
	fmt.Fprintf(o, format+"\n", args...)
}

func (o *Output) flush() {
	o.mu.Lock()
	defer o.mu.Unlock()
	if len(o.partial) > 0 && len(o.lines) < MaxLines {
		o.lines = append(o.lines, string(o.partial))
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

// Runner runs jobs: up to Workers at a time, one at a time per user.
type Runner struct {
	mu      sync.Mutex
	jobs    []*Job
	byID    map[int64]*Job
	next    int64
	queue   chan *Job
	perUser map[int64]*sync.Mutex
	// OnFinish is called after each job (e.g. to refresh caches).
	OnFinish func(*Job)
}

// NewRunner starts a runner with the given number of workers.
func NewRunner(workers int) *Runner {
	r := &Runner{byID: map[int64]*Job{}, queue: make(chan *Job, 1000), perUser: map[int64]*sync.Mutex{}}
	for i := 0; i < max(1, workers); i++ {
		go r.work()
	}
	return r
}

// Submit queues a job.
func (r *Runner) Submit(userID int64, user, title string, fn Func) (*Job, error) {
	r.mu.Lock()
	r.next++
	job := &Job{ID: r.next, UserID: userID, User: user, Title: title, Status: Queued,
		Created: time.Now().UTC(), fn: fn, out: &Output{}}
	r.jobs = append(r.jobs, job)
	r.byID[job.ID] = job
	r.trim()
	r.mu.Unlock()
	select {
	case r.queue <- job:
		return job, nil
	default:
		r.finish(job, Failed, errors.New("too many queued jobs"))
		return nil, errors.New("too many queued jobs; try again later")
	}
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

func (r *Runner) userLock(id int64) *sync.Mutex {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.perUser[id] == nil {
		r.perUser[id] = &sync.Mutex{}
	}
	return r.perUser[id]
}

func (r *Runner) work() {
	for job := range r.queue {
		lock := r.userLock(job.UserID)
		lock.Lock()
		r.mu.Lock()
		if job.Status != Queued {
			r.mu.Unlock()
			lock.Unlock()
			continue
		}
		ctx, cancel := context.WithCancel(context.Background())
		job.cancel = cancel
		job.Status = Running
		t := time.Now().UTC()
		job.Started = &t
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
		lock.Unlock()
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

// Cancel stops a queued or running job.
func (r *Runner) Cancel(id int64) bool {
	r.mu.Lock()
	j := r.byID[id]
	if j == nil {
		r.mu.Unlock()
		return false
	}
	switch j.Status {
	case Queued:
		j.Status = Cancelled
		t := time.Now().UTC()
		j.Finished = &t
	case Running:
		j.cancel()
	}
	r.mu.Unlock()
	return true
}

// Active counts queued and running jobs of a user (0 = all).
func (r *Runner) Active(userID int64) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := 0
	for _, j := range r.jobs {
		if (userID == 0 || j.UserID == userID) && (j.Status == Queued || j.Status == Running) {
			n++
		}
	}
	return n
}
