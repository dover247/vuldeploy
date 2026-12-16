package store

import (
	"errors"
	"strings"
	"testing"

	"golang.org/x/crypto/bcrypt"
)

func open(t *testing.T) *Store {
	t.Helper()
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func TestUsersAndSessions(t *testing.T) {
	s := open(t)
	if _, err := s.CreateUser("Bad Name", "long-enough-pw", RoleUser, false); err == nil {
		t.Error("invalid username accepted")
	}
	if _, err := s.CreateUser("bob", "short", RoleUser, false); err == nil {
		t.Error("short password accepted")
	}
	u, err := s.CreateUser("bob", "long-enough-pw", RoleUser, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateUser("bob", "long-enough-pw", RoleUser, false); err == nil {
		t.Error("duplicate accepted")
	}
	if _, err := s.Authenticate("bob", "wrong-password"); err == nil {
		t.Error("wrong password accepted")
	}
	if _, err := s.Authenticate("bob", "long-enough-pw"); err != nil {
		t.Fatal(err)
	}
	token, err := s.CreateSession(u.ID, "1.2.3.4", "test")
	if err != nil {
		t.Fatal(err)
	}
	if got, err := s.SessionUser(token); err != nil || got.ID != u.ID {
		t.Fatalf("SessionUser = %v, %v", got, err)
	}
	if _, err := s.SessionUser("nope"); err == nil {
		t.Error("unknown token accepted")
	}
	if err := s.SetPassword(u.ID, "another-one-pw"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SessionUser(token); err == nil {
		t.Error("session survived a password change")
	}
	d := true
	token, _ = s.CreateSession(u.ID, "", "")
	if _, err := s.ChangeUser(u.ID, UserUpdate{Disabled: &d}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Authenticate("bob", "another-one-pw"); err == nil {
		t.Error("disabled user logged in")
	}
	if _, err := s.SessionUser(token); err == nil {
		t.Error("disabled user's session still valid")
	}
}

func TestQuotaOverrides(t *testing.T) {
	s := open(t)
	u, _ := s.CreateUser("amy", "long-enough-pw", RoleUser, false)
	n, mem := 4, "1g"
	_, _ = s.ChangeUser(u.ID, UserUpdate{MaxLabs: &n, Memory: &mem})
	got, _ := s.User(u.ID)
	if got.MaxLabs == nil || *got.MaxLabs != 4 || got.Memory == nil || *got.Memory != "1g" {
		t.Fatalf("got %+v", got)
	}
	_, _ = s.ChangeUser(u.ID, UserUpdate{ClearMaxLabs: true, ClearMemory: true})
	got, _ = s.User(u.ID)
	if got.MaxLabs != nil || got.Memory != nil {
		t.Fatalf("not cleared: %+v", got)
	}
}

func TestProgressAndLabs(t *testing.T) {
	s := open(t)
	u, _ := s.CreateUser("pat", "long-enough-pw", RoleUser, false)
	yes, notes := true, "it worked"
	if err := s.UpdateProgress(u.ID, "a/b", ProgressUpdate{Solved: &yes, Notes: &notes}); err != nil {
		t.Fatal(err)
	}
	_ = s.CountDeploy(u.ID, "a/b")
	p, _ := s.ProgressFor(u.ID)
	if p["a/b"] == nil || p["a/b"].Solved == nil || p["a/b"].Notes != notes || p["a/b"].Deploys != 1 {
		t.Fatalf("progress = %+v", p["a/b"])
	}
	if err := s.RecordLab("vdu-pat-x", u.ID, "a/b", 0); err != nil {
		t.Fatal(err)
	}
	exp := int64(1)
	_ = s.SetExpiry("vdu-pat-x", &exp)
	m, _ := s.LabMetas()
	if m["vdu-pat-x"] == nil || *m["vdu-pat-x"].Expires != 1 {
		t.Fatalf("meta = %+v", m["vdu-pat-x"])
	}
	if err := s.DeleteUser(u.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.User(u.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("user not deleted: %v", err)
	}
}

func TestAudit(t *testing.T) {
	s := open(t)
	for _, a := range []string{"login", "deploy", "deploy"} {
		_ = s.Record(Event{User: "ann", IP: "1.1.1.1", Action: a, Target: "t"})
	}
	_ = s.Record(Event{User: "ben", Action: "deploy", Target: "t"})
	ev, _ := s.Audit(AuditQuery{User: "ann", Action: "deploy"})
	if len(ev) != 2 {
		t.Fatalf("got %d events", len(ev))
	}
	ev, _ = s.Audit(AuditQuery{Limit: 2})
	if len(ev) != 2 || ev[0].User != "ben" {
		t.Fatalf("newest first: %+v", ev)
	}
	older, _ := s.Audit(AuditQuery{Before: ev[1].ID})
	if len(older) != 2 {
		t.Fatalf("paging: %d", len(older))
	}
}

func TestPasswordPolicy(t *testing.T) {
	s := open(t)
	for _, pw := range []string{"elevenchars", "password1234", "PASSWORD1234", "Qwerty123456", "aaaaaaaaaaaaaaa",
		"carol-is-great", strings.Repeat("x", 60) + "abcdefghijklm"} {
		if _, err := s.CreateUser("carol", pw, RoleUser, false); err == nil {
			t.Errorf("%q accepted", pw)
		}
	}
	u, err := s.CreateUser("carol", "a-decent-passphrase", RoleUser, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, pw := range []string{"short", "welcome12345", "i-am-CAROL-ok"} {
		if err := s.SetPassword(u.ID, pw); err == nil {
			t.Errorf("SetPassword %q accepted", pw)
		}
	}
	if _, err := HashPassword("12345678"); err == nil {
		t.Error("HashPassword: short password accepted")
	}
	// A hash made under the old 8-character policy still logs in.
	old, _ := bcrypt.GenerateFromPassword([]byte("oldpass1"), bcrypt.MinCost)
	if _, err := s.CreateUser("legacy", string(old), RoleUser, true); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Authenticate("legacy", "oldpass1"); err != nil {
		t.Errorf("old hash: %v", err)
	}
}
