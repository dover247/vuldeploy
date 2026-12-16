package store

import (
	"errors"
	"sync"
	"testing"
)

// An invalid update changes nothing: not even the fields before the bad one.
func TestChangeUserAllOrNothing(t *testing.T) {
	s := open(t)
	u, _ := s.CreateUser("bob", "long-enough-pw1", RoleUser, false)
	token, _ := s.CreateSession(u.ID, "", "")
	yes, bad, role := true, -1, "root"
	for _, up := range []UserUpdate{
		{Disabled: &yes, MaxLabs: &bad},
		{Role: &role, Disabled: &yes},
	} {
		var ie *InputError
		if _, err := s.ChangeUser(u.ID, up); !errors.As(err, &ie) {
			t.Fatalf("%+v: want an input error, got %v", up, err)
		}
	}
	now, _ := s.User(u.ID)
	if now.Disabled || now.Role != RoleUser || now.MaxLabs != nil {
		t.Fatalf("a refused update changed the account: %+v", now)
	}
	if _, err := s.SessionUser(token); err != nil {
		t.Fatal("a refused update ended the sessions")
	}
	n, mem := 4, "1g"
	ch, err := s.ChangeUser(u.ID, UserUpdate{Disabled: &yes, MaxLabs: &n, Memory: &mem})
	if err != nil {
		t.Fatal(err)
	}
	if ch.Before.Disabled || !ch.After.Disabled || *ch.After.MaxLabs != 4 || *ch.After.Memory != "1g" || ch.Sessions != 1 {
		t.Fatalf("change = %+v %+v %d", ch.Before, ch.After, ch.Sessions)
	}
	if _, err := s.SessionUser(token); err == nil {
		t.Error("session survived disabling")
	}
	if got, _ := s.User(u.ID); !got.Disabled || *got.MaxLabs != 4 {
		t.Errorf("stored = %+v", got)
	}
	if _, err := s.ChangeUser(999, UserUpdate{Disabled: &yes}); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown user: %v", err)
	}
}

func TestLastAdminGuard(t *testing.T) {
	s := open(t)
	a, _ := s.CreateUser("alice", "long-enough-pw1", RoleAdmin, false)
	user, yes, no := RoleUser, true, false
	if _, err := s.ChangeUser(a.ID, UserUpdate{Role: &user}); !errors.Is(err, ErrLastAdmin) {
		t.Errorf("demote: %v", err)
	}
	if _, err := s.ChangeUser(a.ID, UserUpdate{Disabled: &yes}); !errors.Is(err, ErrLastAdmin) {
		t.Errorf("disable: %v", err)
	}
	if err := s.DeleteUser(a.ID); !errors.Is(err, ErrLastAdmin) {
		t.Errorf("delete: %v", err)
	}
	if got, _ := s.User(a.ID); got == nil || !got.IsAdmin() || got.Disabled {
		t.Fatalf("the last admin changed: %+v", got)
	}
	// Quota changes and re-enabling are fine; so is a disabled admin's delete.
	n := 2
	if _, err := s.ChangeUser(a.ID, UserUpdate{MaxLabs: &n, Disabled: &no}); err != nil {
		t.Error(err)
	}
	b, _ := s.CreateUser("bob", "long-enough-pw1", RoleAdmin, false)
	if _, err := s.ChangeUser(b.ID, UserUpdate{Disabled: &yes}); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteUser(b.ID); err != nil {
		t.Errorf("delete a disabled admin: %v", err)
	}
}

// Two admins demoting, disabling or deleting each other at once, from two
// processes, never leave zero enabled admins.
func TestLastAdminGuardConcurrent(t *testing.T) {
	dir := t.TempDir()
	s1, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s1.Close()
	s2, err := Open(dir) // another process, e.g. the command line
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()
	user, yes := RoleUser, true
	ops := []func(st *Store, id int64) error{
		func(st *Store, id int64) error { _, err := st.ChangeUser(id, UserUpdate{Role: &user}); return err },
		func(st *Store, id int64) error { _, err := st.ChangeUser(id, UserUpdate{Disabled: &yes}); return err },
		func(st *Store, id int64) error { return st.DeleteUser(id) },
	}
	for round := 0; round < 12; round++ {
		a, err1 := s1.CreateUser(name("a", round), "hash", RoleAdmin, true)
		b, err2 := s1.CreateUser(name("b", round), "hash", RoleAdmin, true)
		if err1 != nil || err2 != nil {
			t.Fatal(err1, err2)
		}
		var wg sync.WaitGroup
		errs := make([]error, 2)
		for i, x := range []struct {
			st *Store
			id int64
		}{{s1, b.ID}, {s2, a.ID}} {
			wg.Add(1)
			go func() {
				defer wg.Done()
				errs[i] = ops[(round+i)%len(ops)](x.st, x.id)
			}()
		}
		wg.Wait()
		if n, _ := adminCount(s1); n < 1 {
			t.Fatalf("round %d: no enabled admin left (%v)", round, errs)
		}
		refused := 0
		for _, err := range errs {
			if errors.Is(err, ErrLastAdmin) {
				refused++
			} else if err != nil {
				t.Fatalf("round %d: %v", round, err)
			}
		}
		if refused != 1 {
			t.Fatalf("round %d: %d refused, want 1 (%v)", round, refused, errs)
		}
		// Back to no enabled admin for the next round.
		for _, u := range []int64{a.ID, b.ID} {
			_, _ = s1.db.Exec(`DELETE FROM users WHERE id = ?`, u)
		}
	}
}

func name(p string, i int) string { return p + string(rune('a'+i%26)) + string(rune('a'+i/26)) }

func TestAuditUserID(t *testing.T) {
	s := open(t)
	old, _ := s.CreateUser("amy", "long-enough-pw1", RoleUser, false)
	_ = s.Record(Event{User: "amy", UserID: old.ID, Action: "auth.login", IP: "10.0.0.1"})
	_ = s.DeleteUser(old.ID)
	again, _ := s.CreateUser("amy", "long-enough-pw1", RoleUser, false)
	_ = s.Record(Event{User: "amy", UserID: again.ID, Action: "auth.login", IP: "10.0.0.2"})
	ev, err := s.Audit(AuditQuery{UserID: again.ID})
	if err != nil || len(ev) != 1 || ev[0].IP != "10.0.0.2" || ev[0].UserID != again.ID {
		t.Fatalf("new account's history: %v %+v", err, ev)
	}
	if ev, _ := s.Audit(AuditQuery{User: "amy"}); len(ev) != 2 {
		t.Errorf("by name (admin audit page): %d", len(ev))
	}
	if ev[0].Result != "success" {
		t.Errorf("default result %q", ev[0].Result)
	}
}

// Old rows get a user_id only when the account they name certainly wrote them.
func TestBackfillAuditUserID(t *testing.T) {
	s := open(t)
	amy, _ := s.CreateUser("amy", "long-enough-pw1", RoleUser, false)
	bob, _ := s.CreateUser("bob", "long-enough-pw1", RoleUser, false)
	ins := func(user, action, target string, at int64) {
		if _, err := s.db.Exec(`INSERT INTO audit (time, user, action, target) VALUES (?, ?, ?, ?)`, at, user, action, target); err != nil {
			t.Fatal(err)
		}
	}
	ins("amy", "auth.login", "", amy.Created-100) // an earlier account named amy
	ins("amy", "auth.login", "", amy.Created+10)  // this amy
	ins("gone", "auth.login", "", amy.Created+10) // a deleted account
	ins("cli:root", "deploy", "", amy.Created+10)
	ins("bob", "auth.login", "", bob.Created+10)
	ins("boss", "user.delete", "bob", bob.Created+5) // the clock went back: unsure
	if err := backfillAuditUserID(s.db); err != nil {
		t.Fatal(err)
	}
	got := map[string][]int64{}
	ev, _ := s.Audit(AuditQuery{Limit: 50})
	for _, e := range ev {
		got[e.User] = append(got[e.User], e.UserID)
	}
	if a := got["amy"]; len(a) != 2 || a[0] != amy.ID || a[1] != 0 {
		t.Errorf("amy: %v (newest first)", a)
	}
	for _, u := range []string{"gone", "cli:root", "bob"} {
		if got[u][0] != 0 {
			t.Errorf("%s attributed: %v", u, got[u])
		}
	}
}

func adminCount(s *Store) (int, error) {
	var n int
	err := s.db.QueryRow(`SELECT count(*) FROM users WHERE role = 'admin' AND disabled = 0`).Scan(&n)
	return n, err
}
