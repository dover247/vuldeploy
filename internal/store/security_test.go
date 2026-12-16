package store

import (
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestAuthReasons(t *testing.T) {
	s := open(t)
	u, _ := s.CreateUser("bob", "long-enough-pw", RoleUser, false)
	reason := func(name, pass string) string {
		_, err := s.Authenticate(name, pass)
		var ae *AuthError
		if !errors.As(err, &ae) {
			return "no AuthError: " + errString(err)
		}
		if ae.Error() != "wrong username or password" {
			t.Errorf("message gives the reason away: %q", ae.Error())
		}
		return ae.Reason
	}
	if r := reason("nobody", "long-enough-pw"); r != ReasonUnknownUser {
		t.Errorf("unknown user: %s", r)
	}
	if r := reason("bob", "wrong-password"); r != ReasonBadPassword {
		t.Errorf("bad password: %s", r)
	}
	d := true
	_, _ = s.ChangeUser(u.ID, UserUpdate{Disabled: &d})
	if r := reason("bob", "long-enough-pw"); r != ReasonDisabled {
		t.Errorf("disabled: %s", r)
	}
}

func errString(err error) string {
	if err == nil {
		return "nil"
	}
	return err.Error()
}

func TestIdleSession(t *testing.T) {
	s := open(t)
	u, _ := s.CreateUser("bob", "long-enough-pw", RoleUser, false)
	token, _ := s.CreateSession(u.ID, "1.2.3.4", "test")
	if _, x, err := s.Session(token, time.Hour); err != nil || len(x.ID) != 12 || x.IP != "1.2.3.4" {
		t.Fatalf("fresh session: %v %+v", err, x)
	}
	_, _ = s.db.Exec(`UPDATE sessions SET last_seen = ?`, time.Now().Add(-2*time.Hour).Unix())
	if _, _, err := s.Session(token, time.Hour); err == nil {
		t.Fatal("idle session accepted")
	}
	if _, _, err := s.Session(token, 0); err == nil {
		t.Error("idle session not deleted")
	}
	// The absolute lifetime.
	token, _ = s.CreateSession(u.ID, "", "")
	var expires int64
	_ = s.db.QueryRow(`SELECT expires - created FROM sessions`).Scan(&expires)
	if time.Duration(expires)*time.Second != SessionTTL || SessionTTL > 7*24*time.Hour {
		t.Errorf("lifetime %ds", expires)
	}
	list, _ := s.Sessions(u.ID, "")
	if len(list) != 1 {
		t.Fatalf("sessions: %v", list)
	}
	if err := s.DeleteSessionByID(u.ID, "zz"); err == nil {
		t.Error("bad session ID accepted")
	}
	if err := s.DeleteSessionByID(u.ID+1, list[0].ID); err == nil {
		t.Error("revoked another user's session")
	}
	if err := s.DeleteSessionByID(u.ID, list[0].ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SessionUser(token); err == nil {
		t.Error("revoked session still valid")
	}
}

// oldSchema is the database of the previous version.
const oldSchema = `
CREATE TABLE users (id INTEGER PRIMARY KEY, username TEXT NOT NULL UNIQUE, password TEXT NOT NULL,
    role TEXT NOT NULL DEFAULT 'user', disabled INTEGER NOT NULL DEFAULT 0, max_labs INTEGER, memory TEXT,
    created INTEGER NOT NULL, last_login INTEGER);
CREATE TABLE sessions (id TEXT PRIMARY KEY, user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    created INTEGER NOT NULL, expires INTEGER NOT NULL, last_seen INTEGER NOT NULL, ip TEXT NOT NULL DEFAULT '',
    agent TEXT NOT NULL DEFAULT '');
CREATE TABLE labs (project TEXT PRIMARY KEY, user_id INTEGER REFERENCES users(id) ON DELETE SET NULL,
    env_path TEXT NOT NULL, created INTEGER NOT NULL, expires INTEGER, expired INTEGER NOT NULL DEFAULT 0);
CREATE TABLE progress (user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE, env_path TEXT NOT NULL,
    solved INTEGER, favorite INTEGER NOT NULL DEFAULT 0, notes TEXT NOT NULL DEFAULT '', deploys INTEGER NOT NULL DEFAULT 0,
    updated INTEGER NOT NULL, PRIMARY KEY (user_id, env_path));
CREATE TABLE audit (id INTEGER PRIMARY KEY, time INTEGER NOT NULL, user TEXT NOT NULL, ip TEXT NOT NULL DEFAULT '',
    action TEXT NOT NULL, target TEXT NOT NULL DEFAULT '', detail TEXT NOT NULL DEFAULT '');
INSERT INTO users (id, username, password, role, created) VALUES (1, 'old', 'x', 'admin', 1), (2, 'gone', 'x', 'user', 1);
INSERT INTO sessions VALUES ('` + "abc" + `', 1, 1, 99999999999, 99999999999, '', '');
INSERT INTO labs (project, user_id, env_path, created) VALUES ('vdu-old-x', 1, 'a/b', 1);
INSERT INTO progress (user_id, env_path, updated) VALUES (1, 'a/b', 1);
INSERT INTO audit (time, user, action, target) VALUES (1, 'old', 'deploy', 't');
`

func TestMigrateOldDatabase(t *testing.T) {
	dir := t.TempDir()
	db, err := sql.Open("sqlite", "file:"+filepath.Join(dir, DBFile))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(oldSchema); err != nil {
		t.Fatal(err)
	}
	_, _ = db.Exec(`DELETE FROM users WHERE id = 2`) // the highest ID, deleted
	db.Close()

	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var ddl string
	_ = s.db.QueryRow(`SELECT sql FROM sqlite_master WHERE name = 'users'`).Scan(&ddl)
	if !strings.Contains(ddl, "AUTOINCREMENT") {
		t.Errorf("users not rebuilt: %s", ddl)
	}
	if u, err := s.UserByName("old"); err != nil || u.ID != 1 || !u.IsAdmin() {
		t.Fatalf("user lost: %v %+v", err, u)
	}
	var n int
	_ = s.db.QueryRow(`SELECT count(*) FROM sessions WHERE user_id = 1`).Scan(&n)
	if n != 1 {
		t.Error("session lost")
	}
	ev, err := s.Audit(AuditQuery{})
	if err != nil || len(ev) != 1 || ev[0].Action != "deploy" || ev[0].Result != "" {
		t.Fatalf("old audit rows: %v %+v", err, ev)
	}
	if ev[0].UserID != 1 {
		t.Errorf("old row of an existing account not attributed: %+v", ev[0])
	}
	if err := s.Record(Event{User: "old", Action: "lab.deploy", Result: "success", RequestID: "r1", Extra: []byte(`{"env":"a/b"}`)}); err != nil {
		t.Fatal(err)
	}
	if m, err := s.Lab("vdu-old-x"); err != nil || m.OwnerName != "" || m.Egress {
		t.Fatalf("lab meta: %v %+v", err, m)
	}
	// From now on, IDs are never reused. (The old admin is demoted first:
	// the last enabled admin cannot be deleted.)
	if _, err := s.db.Exec(`UPDATE users SET role = 'user' WHERE id = 1`); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteUser(1); err != nil {
		t.Fatal(err)
	}
	u, _ := s.CreateUser("new", "long-enough-pw", RoleUser, false)
	if u.ID <= 1 {
		t.Errorf("reused ID %d", u.ID)
	}
	// Foreign keys still work after the rebuild.
	_ = s.db.QueryRow(`SELECT count(*) FROM progress`).Scan(&n)
	if n != 0 {
		t.Error("progress of the deleted user kept: foreign keys broken")
	}
	// Opening again is a no-op.
	s.Close()
	again, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	again.Close()
}

func TestAuditFiltersAndCleaning(t *testing.T) {
	s := open(t)
	_ = s.Record(Event{Time: 100, User: "ann", IP: "1.1.1.1", Action: "auth.login", Result: "failure", Target: "x\nforged line"})
	_ = s.Record(Event{Time: 200, User: "ann", IP: "2.2.2.2", Action: "auth.login", Result: "success", Detail: strings.Repeat("é", 300)})
	_ = s.Record(Event{Time: 300, User: "ben", IP: "1.1.1.1", Action: "lab.deploy", Target: "[1] redis/x"})
	count := func(q AuditQuery) int { ev, _ := s.Audit(q); return len(ev) }
	for name, c := range map[string]struct {
		q    AuditQuery
		want int
	}{
		"ip":     {AuditQuery{IP: "1.1.1.1"}, 2},
		"result": {AuditQuery{Result: "failure"}, 1},
		"since":  {AuditQuery{Since: 150}, 2},
		"until":  {AuditQuery{Until: 250}, 2},
		"range":  {AuditQuery{Since: 150, Until: 250}, 1},
		"target": {AuditQuery{Target: "redis"}, 1},
	} {
		if got := count(c.q); got != c.want {
			t.Errorf("%s: %d events, want %d", name, got, c.want)
		}
	}
	ev, _ := s.Audit(AuditQuery{Result: "failure"})
	if strings.ContainsAny(ev[0].Target, "\n\r") {
		t.Errorf("control characters kept: %q", ev[0].Target)
	}
	ev, _ = s.Audit(AuditQuery{User: "ann", Result: "success"})
	if len(ev[0].Detail) > MaxField || !strings.HasPrefix(ev[0].Detail, "é") || strings.ContainsRune(ev[0].Detail, '�') {
		t.Errorf("detail not capped cleanly: %d bytes", len(ev[0].Detail))
	}
	var all []Event
	_ = s.EachEvent(AuditQuery{Since: 150}, func(e Event) error { all = append(all, e); return nil })
	if len(all) != 2 || all[0].Time != 200 {
		t.Errorf("export: %+v", all)
	}
	if n, err := s.PruneAudit(time.Hour); err != nil || n != 3 {
		t.Errorf("prune: %d %v", n, err)
	}
}
