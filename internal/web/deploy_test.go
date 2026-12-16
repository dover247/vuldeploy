package web

import (
	"context"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/dover247/vuldeploy/internal/jobs"
	"github.com/dover247/vuldeploy/internal/lab"
	"github.com/dover247/vuldeploy/internal/store"
)

// fakeDocker puts a 'docker' on PATH that answers what a deploy asks:
// 'compose up' creates a running container, which 'ps' and 'inspect' then
// report. It returns the file 'compose up' creates.
func fakeDocker(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	up := filepath.Join(dir, "up")
	script := `#!/bin/sh
case "$*" in
*" config --format json"*)
	printf '%s' '{"name":"x","services":{"web":{"image":"example/web:1","ports":[{"target":8080}]}}}' ;;
compose*" up "*)
	touch "` + up + `"; echo "Container web Started" ;;
"ps "*)
	[ -f "` + up + `" ] && echo c0ffee ;;
"inspect --format"*)
	echo null ;;
"inspect "*)
	[ -f "` + up + `" ] || exit 1
	project=$(cat "` + up + `.project" 2>/dev/null)
	printf '[{"Id":"c0ffee","Name":"/web","State":{"Status":"running","Running":true},"Config":{"Labels":{"com.docker.compose.project":"%s"}}}]' "$project" ;;
esac
exit 0
`
	if err := os.WriteFile(filepath.Join(dir, "docker"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return up
}

// Cancelling a deploy while it watches a started lab still records the lab,
// so it expires and counts towards the user's limit (B-1).
func TestCancelledDeployIsRecorded(t *testing.T) {
	up := fakeDocker(t)
	e := setup(t, true)
	u, err := e.db.UserByName("amy")
	if err != nil || u == nil {
		t.Fatal(u, err)
	}
	cat, err := e.s.E.Catalog()
	if err != nil {
		t.Fatal(err)
	}
	env := cat.ByID(1)
	rg := e.s.RangeOf(u)
	project := rg.Project(env.Alias)
	_ = os.WriteFile(up+".project", []byte(project), 0o644)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { // cancel once the lab started, during the settle wait
		for ctx.Err() == nil {
			if _, err := os.Stat(up); err == nil {
				time.Sleep(100 * time.Millisecond)
				cancel()
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
	}()
	start := time.Now()
	out := &jobs.Output{}
	err = e.s.deployOne(ctx, httptest.NewRequest("POST", "/api/actions/up", nil), u, rg, env, lab.Options{}, false, out)
	if err == nil {
		t.Fatal("a cancelled deploy reported success")
	}
	if time.Since(start) > 4*time.Second {
		t.Errorf("the deploy took %v: it waited out the settle time after the cancel", time.Since(start))
	}
	meta, err := e.db.Lab(project)
	if err != nil || meta == nil {
		lines, _ := out.Since(0)
		t.Fatalf("the started lab was not recorded: %v %v\n%v", meta, err, lines)
	}
	if meta.Expires == nil {
		t.Error("the recorded lab has no expiry")
	}
}

// Run returns only after the running jobs were cancelled and had ended, so
// what they record reaches the database before it is closed (S-2).
func TestRunStopsJobs(t *testing.T) {
	e := setup(t, false)
	ctx, stop := context.WithCancel(context.Background())
	started := make(chan struct{})
	var recorded bool
	_, err := e.s.Jobs.Submit(1, "boss", "deploy", func(jctx context.Context, out *jobs.Output) error {
		close(started)
		<-jctx.Done()
		time.Sleep(100 * time.Millisecond) // bookkeeping after the cancel
		recorded = true
		return jctx.Err()
	})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- e.s.Run(ctx, "127.0.0.1:0") }()
	<-started
	stop()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(jobShutdownTimeout + 5*time.Second):
		t.Fatal("Run did not return")
	}
	if !recorded {
		t.Error("Run returned before the job finished its bookkeeping")
	}
	evs, err := e.db.Audit(store.AuditQuery{Action: "job.finish", Limit: 10})
	if err != nil || len(evs) != 1 {
		t.Errorf("job.finish events: %v %v", evs, err)
	}
	if _, err := e.s.Jobs.Submit(1, "boss", "late", func(context.Context, *jobs.Output) error { return nil }); err == nil {
		t.Error("a job was accepted after shutdown")
	}
}
