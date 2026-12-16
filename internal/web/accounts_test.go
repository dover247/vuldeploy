package web

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dover247/vuldeploy/internal/config"
	"github.com/dover247/vuldeploy/internal/store"
)

// fakeDocker puts a docker command on PATH whose 'ps' prints ps and whose
// 'inspect' prints inspect.
func fakeDockerPS(t *testing.T, ps, inspect string) {
	t.Helper()
	dir := t.TempDir()
	script := "#!/bin/sh\ncase \"$1\" in\nps) printf '%s' \"$FAKE_PS\";;\ninspect) printf '%s' \"$FAKE_INSPECT\";;\nesac\n"
	if err := os.WriteFile(filepath.Join(dir, "docker"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("FAKE_PS", ps)
	t.Setenv("FAKE_INSPECT", inspect)
}

// A new account with a deleted account's name does not see its history.
func TestHistoryByAccountID(t *testing.T) {
	e := setup(t, true)
	e.login("amy", "user-pass-2026x")
	old, _ := e.db.UserByName("amy")
	admin := e.login("boss", "admin-pass-2026x")
	if code, out := e.json(admin, "DELETE", "/api/admin/users/"+strconvI(old.ID), ""); code != 200 {
		t.Fatalf("delete: %d %v", code, out)
	}
	if _, err := e.db.CreateUser("amy", "user-pass-2026y", store.RoleUser, false); err != nil {
		t.Fatal(err)
	}
	c := e.login("amy", "user-pass-2026y")
	now, _ := e.db.UserByName("amy")
	_, text := e.do(c, "GET", "/api/history", "", nil)
	ev, _ := e.db.Audit(store.AuditQuery{UserID: old.ID})
	if len(ev) == 0 {
		t.Fatal("the old account's login has no user_id")
	}
	mine, _ := e.db.Audit(store.AuditQuery{UserID: now.ID})
	if len(mine) != 1 || !strings.Contains(text, `"id":`+strconvI(mine[0].ID)) || strings.Count(text, `"id":`) != 1 {
		t.Errorf("history = %s (own events %+v)", text, mine)
	}
}

// A refused update changes nothing and has no side effect.
func TestUpdateUserAllOrNothing(t *testing.T) {
	e := setup(t, true)
	log := e.capture()
	amy, _ := e.db.UserByName("amy")
	user := e.login("amy", "user-pass-2026x")
	admin := e.login("boss", "admin-pass-2026x")
	code, _ := e.json(admin, "PATCH", "/api/admin/users/"+strconvI(amy.ID), `{"disabled":true,"max_labs":-1}`)
	if code != 422 {
		t.Fatalf("invalid update: %d", code)
	}
	if u, _ := e.db.User(amy.ID); u.Disabled {
		t.Error("disabled by a refused update")
	}
	if code, _ := e.json(user, "GET", "/api/me", ""); code != 200 {
		t.Errorf("session ended by a refused update: %d", code)
	}
	if len(log.find("user.disable", nil)) != 0 {
		t.Error("user.disable logged for a refused update")
	}
	code, _ = e.json(admin, "PATCH", "/api/admin/users/"+strconvI(amy.ID), `{"disabled":true,"max_labs":2}`)
	if code != 200 {
		t.Fatalf("update: %d", code)
	}
	d := log.find("user.disable", nil)
	if len(d) != 1 || d[0]["detail"].(map[string]any)["sessions_revoked"].(float64) != 1 {
		t.Errorf("disable events: %v", d)
	}
	if len(log.find("user.quota_change", nil)) != 1 {
		t.Error("no quota event")
	}
	if code, _ := e.json(user, "GET", "/api/me", ""); code != 401 {
		t.Errorf("disabled user's session: %d", code)
	}
}

// Two admins demoting each other at once leave one admin.
func TestLastAdminRace(t *testing.T) {
	e := setup(t, true)
	log := e.capture()
	_, _ = e.db.CreateUser("bea", "admin-pass-2026y", store.RoleAdmin, false)
	boss, _ := e.db.UserByName("boss")
	bea, _ := e.db.UserByName("bea")
	c1, c2 := e.login("boss", "admin-pass-2026x"), e.login("bea", "admin-pass-2026y")
	var wg sync.WaitGroup
	codes := make([]int, 2)
	clients, targets := []*http.Client{c1, c2}, []int64{bea.ID, boss.ID}
	for i := range clients {
		wg.Add(1)
		go func() {
			defer wg.Done()
			codes[i], _ = e.json(clients[i], "PATCH", "/api/admin/users/"+strconvI(targets[i]), `{"role":"user"}`)
		}()
	}
	wg.Wait()
	if n := adminCount(e.db); n != 1 {
		t.Fatalf("%d admins left (%v)", n, codes)
	}
	// The loser is refused as the last admin (422) or, if the winner was
	// first, as no longer an admin (403).
	ok, refused := 0, 0
	for _, c := range codes {
		switch c {
		case 200:
			ok++
		case 422:
			refused++
			if len(log.find("user.role_change", func(m map[string]any) bool { return m["reason"] == "last_admin" })) != 1 {
				t.Error("no denied role change event")
			}
		case 403:
			refused++
		}
	}
	if ok != 1 || refused != 1 {
		t.Errorf("codes %v", codes)
	}
}

func TestCreateUserLeftoverRange(t *testing.T) {
	e := setup(t, true)
	admin := e.login("boss", "admin-pass-2026x")
	fakeDockerPS(t, "c1", `[{"Id":"c1","Config":{"Labels":{"vuldeploy.network":"vdu-zed","com.docker.compose.project":"vdu-zed-x"}}}]`)
	code, out := e.json(admin, "POST", "/api/admin/users", `{"username":"zed","password":"user-pass-2026z"}`)
	if code != 422 || !strings.Contains(out["error"].(string), "vdu-zed") {
		t.Fatalf("leftover range: %d %v", code, out)
	}
	if _, err := e.db.UserByName("zed"); err == nil {
		t.Fatal("created over a leftover range")
	}
	fakeDockerPS(t, "", "")
	if code, out := e.json(admin, "POST", "/api/admin/users", `{"username":"zed","password":"user-pass-2026z"}`); code != 201 {
		t.Fatalf("create: %d %v", code, out)
	}
}

func TestDeployOptionsShared(t *testing.T) {
	st := &config.Settings{Memory: "4g", UserMemory: "2g", UserPids: 512, UserCPUs: "1.0", LabTTL: 8 * time.Hour, Egress: true}
	user := &store.User{Username: "amy", Role: store.RoleUser}
	admin := &store.User{Username: "boss", Role: store.RoleAdmin}
	o, err := DeployOptions(st, user, DeployRequest{})
	if err != nil || o.Egress || !o.ForceMemory || o.Memory != "2g" || o.PidsLimit != 512 || o.CPUs != "1.0" {
		t.Errorf("user: %+v %v", o, err)
	}
	if o, err = DeployOptions(st, user, DeployRequest{Memory: "1g"}); err != nil || o.Memory != "1g" || !o.ForceMemory {
		t.Errorf("user, less memory: %+v %v", o, err)
	}
	yes := true
	if _, err := DeployOptions(st, user, DeployRequest{Egress: &yes}); err == nil {
		t.Error("user got egress")
	}
	if _, err := DeployOptions(st, user, DeployRequest{Memory: "3g"}); err == nil {
		t.Error("user got memory past the quota")
	}
	o, err = DeployOptions(st, admin, DeployRequest{Memory: "8g"})
	if err != nil || !o.Egress || o.ForceMemory || o.Memory != "8g" || o.PidsLimit != 0 {
		t.Errorf("admin: %+v %v", o, err)
	}
}

func TestRangeOwnerAndRearm(t *testing.T) {
	e := setup(t, true)
	st := e.s.S
	st.LabTTL = 8 * time.Hour
	amy, _ := e.db.UserByName("amy")
	if o := RangeOwner(e.db, "vdu-amy"); o == nil || o.ID != amy.ID {
		t.Errorf("owner of vdu-amy: %+v", o)
	}
	if o := RangeOwner(e.db, "vdu-gone"); o == nil || o.IsAdmin() || o.ID != 0 {
		t.Errorf("owner of a deleted user's range: %+v", o)
	}
	if o := RangeOwner(e.db, st.Network); o != nil {
		t.Errorf("owner of the admin range: %+v", o)
	}
	// Created long ago and extended: restarting gives the owner's 8h again,
	// not Expires-Created.
	_ = e.db.RecordDeploy(store.LabMeta{Project: "vdu-amy-x", EnvPath: "a/b"}, amy.ID, time.Hour)
	far := time.Now().Add(40 * time.Hour).Unix()
	_ = e.db.SetExpiry("vdu-amy-x", &far)
	for i := 0; i < 3; i++ {
		if err := RearmLab(e.db, st, "vdu-amy-x", RangeOwner(e.db, "vdu-amy")); err != nil {
			t.Fatal(err)
		}
	}
	m, _ := e.db.Lab("vdu-amy-x")
	if want := time.Now().Add(8 * time.Hour).Unix(); m.Expires == nil || *m.Expires < want-5 || *m.Expires > want+5 {
		t.Errorf("expires %v, want about %d", m.Expires, want)
	}
	// A lab that never expires stays so; with no lifetime, the expiry goes.
	_ = e.db.RecordDeploy(store.LabMeta{Project: "vd-y", EnvPath: "a/b"}, 0, 0)
	_ = RearmLab(e.db, st, "vd-y", nil)
	if m, _ := e.db.Lab("vd-y"); m.Expires != nil {
		t.Errorf("never-expiring lab got %v", *m.Expires)
	}
	st.LabTTL = 0
	_ = RearmLab(e.db, st, "vdu-amy-x", RangeOwner(e.db, "vdu-amy"))
	if m, _ := e.db.Lab("vdu-amy-x"); m.Expires != nil {
		t.Errorf("lab_ttl 0 kept an expiry")
	}
}

func adminCount(db *store.Store) int {
	us, _ := db.Users()
	n := 0
	for _, u := range us {
		if u.Role == store.RoleAdmin && !u.Disabled {
			n++
		}
	}
	return n
}
