// Package store keeps platform data in SQLite: users, sessions, lab
// metadata (owner, expiry), progress and the audit log. What is deployed
// is always read from Docker; the database only adds to it.
package store

import (
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"
	_ "modernc.org/sqlite" // database/sql driver "sqlite"
)

// DBFile is the database file name in the state directory.
const DBFile = "vuldeploy.db"

// Roles.
const (
	RoleAdmin = "admin"
	RoleUser  = "user"
)

// MinPassword is the minimum password length.
const MinPassword = 8

// SessionTTL is how long a login lasts.
const SessionTTL = 30 * 24 * time.Hour

var usernameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,19}$`)

// ErrNotFound means no such row.
var ErrNotFound = errors.New("not found")

// InputError is invalid input from the user.
type InputError struct{ Msg string }

func (e *InputError) Error() string { return e.Msg }

func inputf(format string, args ...any) error { return &InputError{fmt.Sprintf(format, args...)} }

// Store is the database.
type Store struct {
	db *sql.DB
}

const schema = `
CREATE TABLE IF NOT EXISTS users (
    id         INTEGER PRIMARY KEY,
    username   TEXT NOT NULL UNIQUE,
    password   TEXT NOT NULL,
    role       TEXT NOT NULL DEFAULT 'user',
    disabled   INTEGER NOT NULL DEFAULT 0,
    max_labs   INTEGER,           -- NULL: the configured default
    memory     TEXT,              -- NULL: the configured default
    created    INTEGER NOT NULL,
    last_login INTEGER
);
CREATE TABLE IF NOT EXISTS sessions (
    id        TEXT PRIMARY KEY,   -- sha256 of the cookie value
    user_id   INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    created   INTEGER NOT NULL,
    expires   INTEGER NOT NULL,
    last_seen INTEGER NOT NULL,
    ip        TEXT NOT NULL DEFAULT '',
    agent     TEXT NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS labs (
    project  TEXT PRIMARY KEY,
    user_id  INTEGER REFERENCES users(id) ON DELETE SET NULL,
    env_path TEXT NOT NULL,
    created  INTEGER NOT NULL,
    expires  INTEGER,             -- NULL: never
    expired  INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS progress (
    user_id  INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    env_path TEXT NOT NULL,
    solved   INTEGER,             -- unix time, NULL: not solved
    favorite INTEGER NOT NULL DEFAULT 0,
    notes    TEXT NOT NULL DEFAULT '',
    deploys  INTEGER NOT NULL DEFAULT 0,
    updated  INTEGER NOT NULL,
    PRIMARY KEY (user_id, env_path)
);
CREATE TABLE IF NOT EXISTS audit (
    id     INTEGER PRIMARY KEY,
    time   INTEGER NOT NULL,
    user   TEXT NOT NULL,
    ip     TEXT NOT NULL DEFAULT '',
    action TEXT NOT NULL,
    target TEXT NOT NULL DEFAULT '',
    detail TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS audit_time ON audit(time);
CREATE INDEX IF NOT EXISTS audit_user ON audit(user, time);
`

// Open opens (and creates) the database in stateDir.
func Open(stateDir string) (*Store, error) {
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return nil, err
	}
	path := filepath.Join(stateDir, DBFile)
	dsn := "file:" + path + "?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(4)
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, fmt.Errorf("cannot initialise %s: %v", path, err)
	}
	_ = os.Chmod(path, 0o600)
	return &Store{db: db}, nil
}

// Close closes the database.
func (s *Store) Close() error { return s.db.Close() }

func now() int64 { return time.Now().Unix() }

// Passwords --------------------------------------------------------------------

// HashPassword returns a bcrypt hash.
func HashPassword(password string) (string, error) {
	if len(password) < MinPassword {
		return "", inputf("password: at least %d characters", MinPassword)
	}
	if len(password) > 72 {
		return "", inputf("password: at most 72 characters")
	}
	h, err := bcrypt.GenerateFromPassword([]byte(password), 12)
	return string(h), err
}

// dummyHash makes a check for an unknown user take as long as a real one.
var dummyHash, _ = bcrypt.GenerateFromPassword([]byte("not a real password"), 12)

// CheckPassword verifies a password against a stored bcrypt hash.
func CheckPassword(stored, password string) bool {
	return bcrypt.CompareHashAndPassword([]byte(stored), []byte(password)) == nil
}

// Users --------------------------------------------------------------------------

// User is a platform account.
type User struct {
	ID        int64   `json:"id"`
	Username  string  `json:"username"`
	Role      string  `json:"role"`
	Disabled  bool    `json:"disabled"`
	MaxLabs   *int    `json:"max_labs"` // nil: default
	Memory    *string `json:"memory"`   // nil: default
	Created   int64   `json:"created"`
	LastLogin *int64  `json:"last_login"`
	password  string
}

// IsAdmin reports whether the user is an admin.
func (u *User) IsAdmin() bool { return u.Role == RoleAdmin }

// ValidUsername checks a username: lowercase letters, digits and '-'.
func ValidUsername(name string) error {
	if !usernameRe.MatchString(name) {
		return inputf("username: 1-20 lowercase letters, digits or '-', starting with a letter or digit")
	}
	return nil
}

const userColumns = `id, username, password, role, disabled, max_labs, memory, created, last_login`

func scanUser(row interface{ Scan(...any) error }) (*User, error) {
	u := &User{}
	var maxLabs sql.NullInt64
	var memory sql.NullString
	var last sql.NullInt64
	var disabled int
	if err := row.Scan(&u.ID, &u.Username, &u.password, &u.Role, &disabled, &maxLabs, &memory, &u.Created, &last); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	u.Disabled = disabled != 0
	if maxLabs.Valid {
		v := int(maxLabs.Int64)
		u.MaxLabs = &v
	}
	if memory.Valid {
		u.Memory = &memory.String
	}
	if last.Valid {
		u.LastLogin = &last.Int64
	}
	return u, nil
}

// CountUsers returns the number of accounts.
func (s *Store) CountUsers() (int, error) {
	var n int
	err := s.db.QueryRow(`SELECT count(*) FROM users`).Scan(&n)
	return n, err
}

// Users lists every account.
func (s *Store) Users() ([]*User, error) {
	rows, err := s.db.Query(`SELECT ` + userColumns + ` FROM users ORDER BY username`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*User
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// User returns an account by ID.
func (s *Store) User(id int64) (*User, error) {
	return scanUser(s.db.QueryRow(`SELECT `+userColumns+` FROM users WHERE id = ?`, id))
}

// UserByName returns an account by username.
func (s *Store) UserByName(name string) (*User, error) {
	return scanUser(s.db.QueryRow(`SELECT `+userColumns+` FROM users WHERE username = ?`, name))
}

// CreateUser adds an account with a password (or an already hashed one).
func (s *Store) CreateUser(username, password, role string, hashed bool) (*User, error) {
	if err := ValidUsername(username); err != nil {
		return nil, err
	}
	if role != RoleAdmin && role != RoleUser {
		return nil, inputf("role must be %q or %q", RoleAdmin, RoleUser)
	}
	hash := password
	if !hashed {
		var err error
		if hash, err = HashPassword(password); err != nil {
			return nil, err
		}
	}
	res, err := s.db.Exec(`INSERT INTO users (username, password, role, created) VALUES (?, ?, ?, ?)`,
		username, hash, role, now())
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			return nil, inputf("user %q already exists", username)
		}
		return nil, err
	}
	id, _ := res.LastInsertId()
	return s.User(id)
}

// Authenticate checks a username and password. Disabled accounts fail.
func (s *Store) Authenticate(username, password string) (*User, error) {
	u, err := s.UserByName(username)
	if errors.Is(err, ErrNotFound) {
		_ = bcrypt.CompareHashAndPassword(dummyHash, []byte(password))
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if !CheckPassword(u.password, password) || u.Disabled {
		return nil, ErrNotFound
	}
	_, _ = s.db.Exec(`UPDATE users SET last_login = ? WHERE id = ?`, now(), u.ID)
	return u, nil
}

// SetPassword changes a password and ends the user's sessions.
func (s *Store) SetPassword(id int64, password string) error {
	h, err := HashPassword(password)
	if err != nil {
		return err
	}
	if _, err := s.db.Exec(`UPDATE users SET password = ? WHERE id = ?`, h, id); err != nil {
		return err
	}
	_, err = s.db.Exec(`DELETE FROM sessions WHERE user_id = ?`, id)
	return err
}

// UserUpdate is a change to an account; nil fields stay as they are.
type UserUpdate struct {
	Role         *string
	Disabled     *bool
	MaxLabs      *int // -1: back to the default
	Memory       *string
	ClearMemory  bool
	ClearMaxLabs bool
}

// UpdateUser changes role, disabled state or quotas.
func (s *Store) UpdateUser(id int64, up UserUpdate) error {
	if up.Role != nil {
		if *up.Role != RoleAdmin && *up.Role != RoleUser {
			return inputf("role must be %q or %q", RoleAdmin, RoleUser)
		}
		if _, err := s.db.Exec(`UPDATE users SET role = ? WHERE id = ?`, *up.Role, id); err != nil {
			return err
		}
	}
	if up.Disabled != nil {
		if _, err := s.db.Exec(`UPDATE users SET disabled = ? WHERE id = ?`, *up.Disabled, id); err != nil {
			return err
		}
		if *up.Disabled {
			if _, err := s.db.Exec(`DELETE FROM sessions WHERE user_id = ?`, id); err != nil {
				return err
			}
		}
	}
	if up.ClearMaxLabs {
		if _, err := s.db.Exec(`UPDATE users SET max_labs = NULL WHERE id = ?`, id); err != nil {
			return err
		}
	} else if up.MaxLabs != nil {
		if *up.MaxLabs < 0 {
			return inputf("max labs must be 0 (unlimited) or more")
		}
		if _, err := s.db.Exec(`UPDATE users SET max_labs = ? WHERE id = ?`, *up.MaxLabs, id); err != nil {
			return err
		}
	}
	if up.ClearMemory {
		if _, err := s.db.Exec(`UPDATE users SET memory = NULL WHERE id = ?`, id); err != nil {
			return err
		}
	} else if up.Memory != nil {
		if _, err := s.db.Exec(`UPDATE users SET memory = ? WHERE id = ?`, *up.Memory, id); err != nil {
			return err
		}
	}
	return nil
}

// AdminCount returns the number of enabled admins.
func (s *Store) AdminCount() (int, error) {
	var n int
	err := s.db.QueryRow(`SELECT count(*) FROM users WHERE role = 'admin' AND disabled = 0`).Scan(&n)
	return n, err
}

// DeleteUser removes an account, its sessions and its progress.
func (s *Store) DeleteUser(id int64) error {
	_, err := s.db.Exec(`DELETE FROM users WHERE id = ?`, id)
	return err
}

// Sessions ------------------------------------------------------------------------

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// Session is a login.
type Session struct {
	ID       string `json:"id"` // first 12 characters of the hash
	Created  int64  `json:"created"`
	Expires  int64  `json:"expires"`
	LastSeen int64  `json:"last_seen"`
	IP       string `json:"ip"`
	Agent    string `json:"agent"`
	Current  bool   `json:"current"`
}

// CreateSession starts a session and returns the cookie value.
func (s *Store) CreateSession(userID int64, ip, agent string) (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	token := base64.RawURLEncoding.EncodeToString(buf)
	t := now()
	if len(agent) > 200 {
		agent = agent[:200]
	}
	_, err := s.db.Exec(`INSERT INTO sessions (id, user_id, created, expires, last_seen, ip, agent) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		hashToken(token), userID, t, t+int64(SessionTTL/time.Second), t, ip, agent)
	return token, err
}

// SessionUser returns the enabled user owning a valid session.
func (s *Store) SessionUser(token string) (*User, error) {
	if token == "" {
		return nil, ErrNotFound
	}
	id := hashToken(token)
	var userID, expires, lastSeen int64
	err := s.db.QueryRow(`SELECT user_id, expires, last_seen FROM sessions WHERE id = ?`, id).Scan(&userID, &expires, &lastSeen)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	t := now()
	if expires < t {
		_, _ = s.db.Exec(`DELETE FROM sessions WHERE id = ?`, id)
		return nil, ErrNotFound
	}
	u, err := s.User(userID)
	if err != nil {
		return nil, err
	}
	if u.Disabled {
		return nil, ErrNotFound
	}
	if t-lastSeen > 60 {
		_, _ = s.db.Exec(`UPDATE sessions SET last_seen = ? WHERE id = ?`, t, id)
	}
	return u, nil
}

// DeleteSession ends a session by cookie value.
func (s *Store) DeleteSession(token string) error {
	_, err := s.db.Exec(`DELETE FROM sessions WHERE id = ?`, hashToken(token))
	return err
}

// Sessions lists a user's sessions; current marks the one for token.
func (s *Store) Sessions(userID int64, token string) ([]Session, error) {
	rows, err := s.db.Query(`SELECT id, created, expires, last_seen, ip, agent FROM sessions WHERE user_id = ? AND expires > ? ORDER BY last_seen DESC`, userID, now())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	current := hashToken(token)
	var out []Session
	for rows.Next() {
		var x Session
		if err := rows.Scan(&x.ID, &x.Created, &x.Expires, &x.LastSeen, &x.IP, &x.Agent); err != nil {
			return nil, err
		}
		x.Current = x.ID == current
		x.ID = x.ID[:12]
		out = append(out, x)
	}
	return out, rows.Err()
}

// DeleteOtherSessions ends every session of a user except token's.
func (s *Store) DeleteOtherSessions(userID int64, token string) error {
	_, err := s.db.Exec(`DELETE FROM sessions WHERE user_id = ? AND id != ?`, userID, hashToken(token))
	return err
}

// PruneSessions removes expired sessions.
func (s *Store) PruneSessions() error {
	_, err := s.db.Exec(`DELETE FROM sessions WHERE expires < ?`, now())
	return err
}

// Labs -----------------------------------------------------------------------------

// LabMeta is what the database knows about a deployed lab.
type LabMeta struct {
	Project string `json:"project"`
	UserID  *int64 `json:"user_id"`
	EnvPath string `json:"env_path"`
	Created int64  `json:"created"`
	Expires *int64 `json:"expires"`
	Expired bool   `json:"expired"` // the expiry action already ran
}

// RecordLab notes a (re)deployed lab; ttl 0 means no expiry.
func (s *Store) RecordLab(project string, userID int64, envPath string, ttl time.Duration) error {
	var expires any
	if ttl > 0 {
		expires = now() + int64(ttl/time.Second)
	}
	var uid any
	if userID > 0 {
		uid = userID
	}
	_, err := s.db.Exec(`INSERT INTO labs (project, user_id, env_path, created, expires, expired) VALUES (?, ?, ?, ?, ?, 0)
        ON CONFLICT(project) DO UPDATE SET user_id = excluded.user_id, env_path = excluded.env_path,
        created = excluded.created, expires = excluded.expires, expired = 0`, project, uid, envPath, now(), expires)
	return err
}

// LabMetas returns metadata for every known lab, by project.
func (s *Store) LabMetas() (map[string]*LabMeta, error) {
	rows, err := s.db.Query(`SELECT project, user_id, env_path, created, expires, expired FROM labs`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]*LabMeta{}
	for rows.Next() {
		m := &LabMeta{}
		var uid, exp sql.NullInt64
		var expired int
		if err := rows.Scan(&m.Project, &uid, &m.EnvPath, &m.Created, &exp, &expired); err != nil {
			return nil, err
		}
		if uid.Valid {
			m.UserID = &uid.Int64
		}
		if exp.Valid {
			m.Expires = &exp.Int64
		}
		m.Expired = expired != 0
		out[m.Project] = m
	}
	return out, rows.Err()
}

// SetExpiry changes when a lab expires (nil: never) and re-arms it.
func (s *Store) SetExpiry(project string, expires *int64) error {
	_, err := s.db.Exec(`UPDATE labs SET expires = ?, expired = 0 WHERE project = ?`, expires, project)
	return err
}

// MarkExpired records that the expiry action ran.
func (s *Store) MarkExpired(project string) error {
	_, err := s.db.Exec(`UPDATE labs SET expired = 1 WHERE project = ?`, project)
	return err
}

// ForgetLab removes a lab's metadata.
func (s *Store) ForgetLab(project string) error {
	_, err := s.db.Exec(`DELETE FROM labs WHERE project = ?`, project)
	return err
}

// Progress -------------------------------------------------------------------------

// Progress is one user's record for one environment.
type Progress struct {
	EnvPath  string `json:"env_path"`
	Solved   *int64 `json:"solved"`
	Favorite bool   `json:"favorite"`
	Notes    string `json:"notes"`
	Deploys  int    `json:"deploys"`
	Updated  int64  `json:"updated"`
}

// ProgressFor returns a user's records by environment path.
func (s *Store) ProgressFor(userID int64) (map[string]*Progress, error) {
	rows, err := s.db.Query(`SELECT env_path, solved, favorite, notes, deploys, updated FROM progress WHERE user_id = ?`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]*Progress{}
	for rows.Next() {
		p := &Progress{}
		var solved sql.NullInt64
		var fav int
		if err := rows.Scan(&p.EnvPath, &solved, &fav, &p.Notes, &p.Deploys, &p.Updated); err != nil {
			return nil, err
		}
		if solved.Valid {
			p.Solved = &solved.Int64
		}
		p.Favorite = fav != 0
		out[p.EnvPath] = p
	}
	return out, rows.Err()
}

// ProgressUpdate changes a record; nil fields stay as they are.
type ProgressUpdate struct {
	Solved   *bool
	Favorite *bool
	Notes    *string
}

// UpdateProgress changes a user's record for an environment.
func (s *Store) UpdateProgress(userID int64, envPath string, up ProgressUpdate) error {
	t := now()
	if _, err := s.db.Exec(`INSERT INTO progress (user_id, env_path, updated) VALUES (?, ?, ?) ON CONFLICT DO NOTHING`, userID, envPath, t); err != nil {
		return err
	}
	if up.Solved != nil {
		var v any
		if *up.Solved {
			v = t
		}
		if _, err := s.db.Exec(`UPDATE progress SET solved = ?, updated = ? WHERE user_id = ? AND env_path = ?`, v, t, userID, envPath); err != nil {
			return err
		}
	}
	if up.Favorite != nil {
		if _, err := s.db.Exec(`UPDATE progress SET favorite = ?, updated = ? WHERE user_id = ? AND env_path = ?`, *up.Favorite, t, userID, envPath); err != nil {
			return err
		}
	}
	if up.Notes != nil {
		if len(*up.Notes) > 20000 {
			return inputf("notes: at most 20000 characters")
		}
		if _, err := s.db.Exec(`UPDATE progress SET notes = ?, updated = ? WHERE user_id = ? AND env_path = ?`, *up.Notes, t, userID, envPath); err != nil {
			return err
		}
	}
	return nil
}

// CountDeploy adds one to a user's deploy count for an environment.
func (s *Store) CountDeploy(userID int64, envPath string) error {
	_, err := s.db.Exec(`INSERT INTO progress (user_id, env_path, deploys, updated) VALUES (?, ?, 1, ?)
        ON CONFLICT(user_id, env_path) DO UPDATE SET deploys = deploys + 1, updated = excluded.updated`, userID, envPath, now())
	return err
}

// Audit ----------------------------------------------------------------------------

// Event is one audit log entry.
type Event struct {
	ID     int64  `json:"id"`
	Time   int64  `json:"time"`
	User   string `json:"user"`
	IP     string `json:"ip"`
	Action string `json:"action"`
	Target string `json:"target"`
	Detail string `json:"detail"`
}

// Log records an audit event.
func (s *Store) Log(user, ip, action, target, detail string) {
	_, _ = s.db.Exec(`INSERT INTO audit (time, user, ip, action, target, detail) VALUES (?, ?, ?, ?, ?, ?)`,
		now(), user, ip, action, target, detail)
}

// AuditQuery filters the audit log.
type AuditQuery struct {
	User   string
	Action string
	Before int64 // ID; 0 = newest
	Limit  int
}

// Audit returns events, newest first.
func (s *Store) Audit(q AuditQuery) ([]Event, error) {
	where, args := []string{"1=1"}, []any{}
	if q.User != "" {
		where, args = append(where, "user = ?"), append(args, q.User)
	}
	if q.Action != "" {
		where, args = append(where, "action = ?"), append(args, q.Action)
	}
	if q.Before > 0 {
		where, args = append(where, "id < ?"), append(args, q.Before)
	}
	if q.Limit <= 0 || q.Limit > 500 {
		q.Limit = 100
	}
	rows, err := s.db.Query(`SELECT id, time, user, ip, action, target, detail FROM audit WHERE `+
		strings.Join(where, " AND ")+` ORDER BY id DESC LIMIT ?`, append(args, q.Limit)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Event{}
	for rows.Next() {
		var e Event
		if err := rows.Scan(&e.ID, &e.Time, &e.User, &e.IP, &e.Action, &e.Target, &e.Detail); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// PruneAudit deletes events older than the given age.
func (s *Store) PruneAudit(age time.Duration) error {
	_, err := s.db.Exec(`DELETE FROM audit WHERE time < ?`, now()-int64(age/time.Second))
	return err
}
