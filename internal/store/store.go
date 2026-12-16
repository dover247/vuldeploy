// Package store keeps platform data in SQLite: users, sessions, lab
// metadata (owner, expiry), progress and the audit log. What is deployed
// is always read from Docker; the database only adds to it.
package store

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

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

// SessionTTL is the longest a login lasts, however active it is.
const SessionTTL = 7 * 24 * time.Hour

var usernameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,19}$`)

// ErrNotFound means no such row.
var ErrNotFound = errors.New("not found")

// ErrLastAdmin means a change would leave no enabled admin.
var ErrLastAdmin = errors.New("the last enabled admin cannot be demoted, disabled or deleted")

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
    id         INTEGER PRIMARY KEY AUTOINCREMENT, -- never reused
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
    -- owner_name, egress, risky: added by migrate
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
    -- result, reason, ua, owner, request_id, extra, user_id: added by migrate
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
	if err := migrate(db); err != nil {
		db.Close()
		return nil, fmt.Errorf("cannot upgrade %s: %v", path, err)
	}
	_ = os.Chmod(path, 0o600)
	return &Store{db: db}, nil
}

// added are columns of later versions, created when missing.
var added = map[string][]string{
	"audit": {"result TEXT NOT NULL DEFAULT ''", "reason TEXT NOT NULL DEFAULT ''", "ua TEXT NOT NULL DEFAULT ''",
		"owner TEXT NOT NULL DEFAULT ''", "request_id TEXT NOT NULL DEFAULT ''", "extra TEXT NOT NULL DEFAULT ''",
		"user_id INTEGER"}, // the actor's account; NULL: unknown (anonymous, CLI, or before this column)
	"labs": {"owner_name TEXT NOT NULL DEFAULT ''", "egress INTEGER NOT NULL DEFAULT 0", "risky INTEGER NOT NULL DEFAULT 0"},
}

func columns(db *sql.DB, table string) (map[string]bool, error) {
	rows, err := db.Query(`SELECT name FROM pragma_table_info(?)`, table)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		out[name] = true
	}
	return out, rows.Err()
}

// migrate upgrades a database made by an older version.
func migrate(db *sql.DB) error {
	newAuditUserID := false
	for _, table := range []string{"audit", "labs"} {
		have, err := columns(db, table)
		if err != nil {
			return err
		}
		for _, c := range added[table] {
			name, _, _ := strings.Cut(c, " ")
			if have[name] {
				continue
			}
			if _, err := db.Exec(`ALTER TABLE ` + table + ` ADD COLUMN ` + c); err != nil {
				return err
			}
			if table == "audit" && name == "user_id" {
				newAuditUserID = true
			}
		}
	}
	for _, q := range []string{`CREATE INDEX IF NOT EXISTS audit_ip ON audit(ip, time)`,
		`CREATE INDEX IF NOT EXISTS audit_user_id ON audit(user_id, id)`} {
		if _, err := db.Exec(q); err != nil {
			return err
		}
	}
	if err := autoincrementUsers(db); err != nil {
		return err
	}
	if newAuditUserID {
		return backfillAuditUserID(db)
	}
	return nil
}

// backfillAuditUserID attributes old audit rows to accounts where that is
// certain: the row's actor is the name of an existing account, and the row
// was written after that account was created (names are unique, so no other
// account had the name then). Rows of a deleted account, or of an earlier
// account with a reused name, stay unattributed and out of anyone's history.
// A name whose deletion was logged after its current account's creation
// (the clock went back) is left alone too.
func backfillAuditUserID(db *sql.DB) error {
	_, err := db.Exec(`UPDATE audit SET user_id = (
            SELECT u.id FROM users u WHERE u.username = audit.user AND audit.time >= u.created)
        WHERE user_id IS NULL AND EXISTS (
            SELECT 1 FROM users u WHERE u.username = audit.user AND audit.time >= u.created
            AND NOT EXISTS (SELECT 1 FROM audit d WHERE d.action IN ('user.delete', 'user-delete')
                AND d.target = u.username AND d.time >= u.created))`)
	return err
}

// autoincrementUsers rebuilds an old users table, whose IDs could be reused
// after a delete: a new account must never inherit an old one's jobs.
func autoincrementUsers(db *sql.DB) error {
	var ddl string
	if err := db.QueryRow(`SELECT sql FROM sqlite_master WHERE type = 'table' AND name = 'users'`).Scan(&ddl); err != nil {
		return err
	}
	if strings.Contains(strings.ToUpper(ddl), "AUTOINCREMENT") {
		return nil
	}
	ctx := context.Background()
	conn, err := db.Conn(ctx) // foreign_keys is set per connection
	if err != nil {
		return err
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, `PRAGMA foreign_keys = OFF`); err != nil {
		return err
	}
	defer func() { _, _ = conn.ExecContext(ctx, `PRAGMA foreign_keys = ON`) }()
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for _, q := range []string{
		`CREATE TABLE users_new (
    id         INTEGER PRIMARY KEY AUTOINCREMENT, -- never reused
    username   TEXT NOT NULL UNIQUE,
    password   TEXT NOT NULL,
    role       TEXT NOT NULL DEFAULT 'user',
    disabled   INTEGER NOT NULL DEFAULT 0,
    max_labs   INTEGER,           -- NULL: the configured default
    memory     TEXT,              -- NULL: the configured default
    created    INTEGER NOT NULL,
    last_login INTEGER
)`,
		`INSERT INTO users_new (` + userColumns + `) SELECT ` + userColumns + ` FROM users`,
		`DROP TABLE users`,
		`ALTER TABLE users_new RENAME TO users`,
	} {
		if _, err := tx.ExecContext(ctx, q); err != nil {
			return err
		}
	}
	rows, err := tx.QueryContext(ctx, `PRAGMA foreign_key_check`)
	if err != nil {
		return err
	}
	bad := rows.Next()
	rows.Close()
	if bad {
		return errors.New("foreign key check failed after rebuilding users")
	}
	return tx.Commit()
}

// Close closes the database.
func (s *Store) Close() error { return s.db.Close() }

// execer is a connection inside a transaction.
type execer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// writeTx runs fn in a transaction that takes the write lock first (BEGIN
// IMMEDIATE), so what fn reads cannot change before it commits, even from
// another process using the same database. An error from fn rolls back.
func (s *Store) writeTx(fn func(ctx context.Context, tx execer) error) (err error) {
	ctx := context.Background()
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, `BEGIN IMMEDIATE`); err != nil {
		return err
	}
	done := false
	defer func() {
		if !done {
			_, _ = conn.ExecContext(ctx, `ROLLBACK`)
		}
	}()
	if err := fn(ctx, conn); err != nil {
		return err
	}
	if _, err := conn.ExecContext(ctx, `COMMIT`); err != nil {
		return err
	}
	done = true
	return nil
}

// enabledAdminsExcept counts the enabled admins other than id.
func enabledAdminsExcept(ctx context.Context, tx execer, id int64) (int, error) {
	var n int
	err := tx.QueryRowContext(ctx, `SELECT count(*) FROM users WHERE role = 'admin' AND disabled = 0 AND id <> ?`, id).Scan(&n)
	return n, err
}

func now() int64 { return time.Now().Unix() }

// Passwords --------------------------------------------------------------------

// HashPassword returns a bcrypt hash of a new password that meets the
// policy (see checkPassword).
func HashPassword(password string) (string, error) {
	if err := checkPassword("", password); err != nil {
		return "", err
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
		if err := checkPassword(username, password); err != nil {
			return nil, err
		}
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

// Reasons a login fails, for the audit log only: people are told
// "wrong username or password" whatever the reason.
const (
	ReasonUnknownUser = "unknown_user"
	ReasonBadPassword = "bad_password"
	ReasonDisabled    = "disabled"
)

// AuthError is a failed login; Reason is one of the Reason constants.
type AuthError struct{ Reason string }

func (e *AuthError) Error() string { return "wrong username or password" }

// Authenticate checks a username and password. Disabled accounts fail.
// A wrong login returns an *AuthError.
func (s *Store) Authenticate(username, password string) (*User, error) {
	u, err := s.UserByName(username)
	if errors.Is(err, ErrNotFound) {
		_ = bcrypt.CompareHashAndPassword(dummyHash, []byte(password))
		return nil, &AuthError{ReasonUnknownUser}
	}
	if err != nil {
		return nil, err
	}
	if !CheckPassword(u.password, password) {
		return nil, &AuthError{ReasonBadPassword}
	}
	if u.Disabled {
		return nil, &AuthError{ReasonDisabled}
	}
	_, _ = s.db.Exec(`UPDATE users SET last_login = ? WHERE id = ?`, now(), u.ID)
	return u, nil
}

// SetPassword changes a password and ends the user's sessions.
func (s *Store) SetPassword(id int64, password string) error {
	u, err := s.User(id)
	if err != nil {
		return err
	}
	if err := checkPassword(u.Username, password); err != nil {
		return err
	}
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
// ClearMaxLabs and ClearMemory put a quota back to the configured default
// and win over MaxLabs and Memory. Memory is validated by the caller.
type UserUpdate struct {
	Role         *string
	Disabled     *bool
	MaxLabs      *int // 0: unlimited; negative values are refused
	Memory       *string
	ClearMemory  bool
	ClearMaxLabs bool
}

// UserChange is what ChangeUser did.
type UserChange struct {
	Before, After *User
	Sessions      int // sessions ended because the update disabled the account
}

// UpdateUser changes role, disabled state or quotas; see ChangeUser.
func (s *Store) UpdateUser(id int64, up UserUpdate) error {
	_, err := s.ChangeUser(id, up)
	return err
}

// ChangeUser validates an update, then applies all of it in one transaction,
// or nothing. Disabling ends the account's sessions in the same transaction.
// It returns ErrLastAdmin, and changes nothing, when the update would leave
// no enabled admin.
func (s *Store) ChangeUser(id int64, up UserUpdate) (*UserChange, error) {
	if up.Role != nil && *up.Role != RoleAdmin && *up.Role != RoleUser {
		return nil, inputf("role must be %q or %q", RoleAdmin, RoleUser)
	}
	if !up.ClearMaxLabs && up.MaxLabs != nil && *up.MaxLabs < 0 {
		return nil, inputf("max labs must be 0 (unlimited) or more")
	}
	ch := &UserChange{}
	err := s.writeTx(func(ctx context.Context, tx execer) error {
		before, err := scanUser(tx.QueryRowContext(ctx, `SELECT `+userColumns+` FROM users WHERE id = ?`, id))
		if err != nil {
			return err
		}
		after := *before
		if up.Role != nil {
			after.Role = *up.Role
		}
		if up.Disabled != nil {
			after.Disabled = *up.Disabled
		}
		switch {
		case up.ClearMaxLabs:
			after.MaxLabs = nil
		case up.MaxLabs != nil:
			v := *up.MaxLabs
			after.MaxLabs = &v
		}
		switch {
		case up.ClearMemory:
			after.Memory = nil
		case up.Memory != nil:
			v := *up.Memory
			after.Memory = &v
		}
		if before.IsAdmin() && !before.Disabled && (!after.IsAdmin() || after.Disabled) {
			if n, err := enabledAdminsExcept(ctx, tx, id); err != nil {
				return err
			} else if n == 0 {
				return ErrLastAdmin
			}
		}
		if _, err := tx.ExecContext(ctx, `UPDATE users SET role = ?, disabled = ?, max_labs = ?, memory = ? WHERE id = ?`,
			after.Role, after.Disabled, after.MaxLabs, after.Memory, id); err != nil {
			return err
		}
		if up.Disabled != nil && *up.Disabled {
			res, err := tx.ExecContext(ctx, `DELETE FROM sessions WHERE user_id = ?`, id)
			if err != nil {
				return err
			}
			n, _ := res.RowsAffected()
			ch.Sessions = int(n)
		}
		ch.Before, ch.After = before, &after
		return nil
	})
	if err != nil {
		return nil, err
	}
	return ch, nil
}

// AdminCount returns the number of enabled admins.
func (s *Store) AdminCount() (int, error) {
	var n int
	err := s.db.QueryRow(`SELECT count(*) FROM users WHERE role = 'admin' AND disabled = 0`).Scan(&n)
	return n, err
}

// DeleteUser removes an account, its sessions and its progress. It returns
// ErrLastAdmin, and deletes nothing, for the last enabled admin.
func (s *Store) DeleteUser(id int64) error {
	return s.writeTx(func(ctx context.Context, tx execer) error {
		u, err := scanUser(tx.QueryRowContext(ctx, `SELECT `+userColumns+` FROM users WHERE id = ?`, id))
		if err != nil {
			return err
		}
		if u.IsAdmin() && !u.Disabled {
			if n, err := enabledAdminsExcept(ctx, tx, id); err != nil {
				return err
			} else if n == 0 {
				return ErrLastAdmin
			}
		}
		_, err = tx.ExecContext(ctx, `DELETE FROM users WHERE id = ?`, id)
		return err
	})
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
	u, _, err := s.Session(token, 0)
	return u, err
}

// Session returns the enabled user owning a valid session, and the session.
// A session unused for longer than idle (0: no limit) ends.
func (s *Store) Session(token string, idle time.Duration) (*User, *Session, error) {
	if token == "" {
		return nil, nil, ErrNotFound
	}
	id := hashToken(token)
	x := &Session{}
	var userID int64
	err := s.db.QueryRow(`SELECT user_id, created, expires, last_seen, ip, agent FROM sessions WHERE id = ?`, id).
		Scan(&userID, &x.Created, &x.Expires, &x.LastSeen, &x.IP, &x.Agent)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil, ErrNotFound
	}
	if err != nil {
		return nil, nil, err
	}
	t := now()
	if x.Expires < t || (idle > 0 && t-x.LastSeen > int64(idle/time.Second)) {
		_, _ = s.db.Exec(`DELETE FROM sessions WHERE id = ?`, id)
		return nil, nil, ErrNotFound
	}
	u, err := s.User(userID)
	if err != nil {
		return nil, nil, err
	}
	if u.Disabled {
		return nil, nil, ErrNotFound
	}
	if t-x.LastSeen > 60 {
		_, _ = s.db.Exec(`UPDATE sessions SET last_seen = ? WHERE id = ?`, t, id)
	}
	x.ID, x.Current = id[:12], true
	return u, x, nil
}

// SetSessionIP records the address a session is now used from.
func (s *Store) SetSessionIP(token, ip string) error {
	_, err := s.db.Exec(`UPDATE sessions SET ip = ? WHERE id = ?`, ip, hashToken(token))
	return err
}

// DeleteSessions ends every session of a user and returns how many.
func (s *Store) DeleteSessions(userID int64) (int, error) {
	res, err := s.db.Exec(`DELETE FROM sessions WHERE user_id = ?`, userID)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return int(n), nil
}

var sessionIDRe = regexp.MustCompile(`^[0-9a-f]{12}$`)

// DeleteSessionByID ends one session of a user by its short ID, as
// Sessions lists it.
func (s *Store) DeleteSessionByID(userID int64, short string) error {
	if !sessionIDRe.MatchString(short) {
		return ErrNotFound
	}
	res, err := s.db.Exec(`DELETE FROM sessions WHERE user_id = ? AND substr(id, 1, 12) = ?`, userID, short)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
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
	Project   string `json:"project"`
	UserID    *int64 `json:"user_id"`
	OwnerName string `json:"owner_name"` // who deployed it, kept after they are deleted
	EnvPath   string `json:"env_path"`
	Created   int64  `json:"created"`
	Expires   *int64 `json:"expires"`
	Expired   bool   `json:"expired"` // the expiry action already ran
	Egress    bool   `json:"egress"`
	Risky     bool   `json:"risky"` // deployed with weakened isolation
}

// RecordLab notes a (re)deployed lab; ttl 0 means no expiry.
func (s *Store) RecordLab(project string, userID int64, envPath string, ttl time.Duration) error {
	return s.RecordDeploy(LabMeta{Project: project, EnvPath: envPath}, userID, ttl)
}

// RecordDeploy notes a (re)deployed lab, who deployed it and how; ttl 0
// means no expiry. UserID, Created, Expires and Expired of m are ignored.
func (s *Store) RecordDeploy(m LabMeta, userID int64, ttl time.Duration) error {
	var expires any
	if ttl > 0 {
		expires = now() + int64(ttl/time.Second)
	}
	var uid any
	if userID > 0 {
		uid = userID
	}
	_, err := s.db.Exec(`INSERT INTO labs (project, user_id, env_path, created, expires, expired, owner_name, egress, risky)
        VALUES (?, ?, ?, ?, ?, 0, ?, ?, ?)
        ON CONFLICT(project) DO UPDATE SET user_id = excluded.user_id, env_path = excluded.env_path,
        created = excluded.created, expires = excluded.expires, expired = 0, owner_name = excluded.owner_name,
        egress = excluded.egress, risky = excluded.risky`,
		m.Project, uid, m.EnvPath, now(), expires, m.OwnerName, m.Egress, m.Risky)
	return err
}

const labColumns = `project, user_id, env_path, created, expires, expired, owner_name, egress, risky`

func scanLab(row interface{ Scan(...any) error }) (*LabMeta, error) {
	m := &LabMeta{}
	var uid, exp sql.NullInt64
	var expired, egress, risky int
	if err := row.Scan(&m.Project, &uid, &m.EnvPath, &m.Created, &exp, &expired, &m.OwnerName, &egress, &risky); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	if uid.Valid {
		m.UserID = &uid.Int64
	}
	if exp.Valid {
		m.Expires = &exp.Int64
	}
	m.Expired, m.Egress, m.Risky = expired != 0, egress != 0, risky != 0
	return m, nil
}

// Lab returns the metadata of one lab.
func (s *Store) Lab(project string) (*LabMeta, error) {
	return scanLab(s.db.QueryRow(`SELECT `+labColumns+` FROM labs WHERE project = ?`, project))
}

// LabMetas returns metadata for every known lab, by project.
func (s *Store) LabMetas() (map[string]*LabMeta, error) {
	rows, err := s.db.Query(`SELECT ` + labColumns + ` FROM labs`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]*LabMeta{}
	for rows.Next() {
		m, err := scanLab(rows)
		if err != nil {
			return nil, err
		}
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

// Event is one audit log entry. Action is the event name (auth.login,
// lab.deploy ...); Extra holds the rest of the event as a JSON object.
type Event struct {
	ID        int64           `json:"id"`
	Time      int64           `json:"time"`
	User      string          `json:"user"`
	UserID    int64           `json:"user_id,omitempty"` // the actor's account; 0: unknown
	IP        string          `json:"ip"`
	Action    string          `json:"action"`
	Target    string          `json:"target"`
	Detail    string          `json:"detail"`
	Result    string          `json:"result"`
	Reason    string          `json:"reason"`
	UA        string          `json:"ua"`
	Owner     string          `json:"owner"`
	RequestID string          `json:"request_id"`
	Extra     json.RawMessage `json:"extra,omitempty"`
}

// MaxField is the longest target or detail stored.
const MaxField = 256

// Clean replaces control characters (which could forge log lines) and caps
// s at n bytes without splitting a character.
func Clean(s string, n int) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, strings.ToValidUTF8(s, "?"))
	if len(s) > n {
		s = s[:n]
		for len(s) > 0 && !utf8.ValidString(s) {
			s = s[:len(s)-1]
		}
	}
	return s
}

// Log records a simple audit event.
func (s *Store) Log(user, ip, action, target, detail string) error {
	return s.Record(Event{User: user, IP: ip, Action: action, Target: target, Detail: detail})
}

// Record stores an audit event; Time 0 means now.
func (s *Store) Record(e Event) error {
	if e.Time == 0 {
		e.Time = now()
	}
	if e.Result == "" {
		e.Result = "success"
	}
	extra := string(e.Extra)
	if len(extra) > 16<<10 || (extra != "" && !json.Valid(e.Extra)) {
		extra = ""
	}
	var uid any
	if e.UserID > 0 {
		uid = e.UserID
	}
	_, err := s.db.Exec(`INSERT INTO audit (time, user, ip, action, target, detail, result, reason, ua, owner, request_id, extra, user_id)
        VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		e.Time, Clean(e.User, 80), Clean(e.IP, 64), Clean(e.Action, 64), Clean(e.Target, MaxField),
		Clean(e.Detail, MaxField), Clean(e.Result, 16), Clean(e.Reason, 64), Clean(e.UA, MaxField),
		Clean(e.Owner, 80), Clean(e.RequestID, 32), extra, uid)
	return err
}

// AuditQuery filters the audit log.
type AuditQuery struct {
	User   string
	UserID int64 // the actor's account (0: any)
	Action string
	IP     string
	Target string // part of the target
	Result string
	Since  int64 // unix time, 0 = any
	Until  int64
	Before int64 // ID; 0 = newest
	Limit  int
}

func (q AuditQuery) where() (string, []any) {
	where, args := []string{"1=1"}, []any{}
	add := func(cond string, v any) { where, args = append(where, cond), append(args, v) }
	if q.User != "" {
		add("user = ?", q.User)
	}
	if q.UserID > 0 {
		add("user_id = ?", q.UserID)
	}
	if q.Action != "" {
		add("action = ?", q.Action)
	}
	if q.IP != "" {
		add("ip = ?", q.IP)
	}
	if q.Target != "" {
		add("instr(target, ?) > 0", q.Target)
	}
	if q.Result != "" {
		add("result = ?", q.Result)
	}
	if q.Since > 0 {
		add("time >= ?", q.Since)
	}
	if q.Until > 0 {
		add("time <= ?", q.Until)
	}
	if q.Before > 0 {
		add("id < ?", q.Before)
	}
	return strings.Join(where, " AND "), args
}

const auditColumns = `id, time, user, ip, action, target, detail, result, reason, ua, owner, request_id, extra, user_id`

func scanEvent(rows *sql.Rows) (Event, error) {
	var e Event
	var extra string
	var uid sql.NullInt64
	err := rows.Scan(&e.ID, &e.Time, &e.User, &e.IP, &e.Action, &e.Target, &e.Detail, &e.Result, &e.Reason,
		&e.UA, &e.Owner, &e.RequestID, &extra, &uid)
	if extra != "" {
		e.Extra = json.RawMessage(extra)
	}
	e.UserID = uid.Int64
	return e, err
}

// Audit returns events, newest first.
func (s *Store) Audit(q AuditQuery) ([]Event, error) {
	if q.Limit <= 0 || q.Limit > 500 {
		q.Limit = 100
	}
	where, args := q.where()
	rows, err := s.db.Query(`SELECT `+auditColumns+` FROM audit WHERE `+where+` ORDER BY id DESC LIMIT ?`, append(args, q.Limit)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Event{}
	for rows.Next() {
		e, err := scanEvent(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// EachEvent calls fn for every matching event, oldest first, and stops at
// fn's first error. Limit and Before are ignored.
func (s *Store) EachEvent(q AuditQuery, fn func(Event) error) error {
	q.Before = 0
	where, args := q.where()
	rows, err := s.db.Query(`SELECT `+auditColumns+` FROM audit WHERE `+where+` ORDER BY id`, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		e, err := scanEvent(rows)
		if err != nil {
			return err
		}
		if err := fn(e); err != nil {
			return err
		}
	}
	return rows.Err()
}

// PruneAudit deletes events older than the given age and returns how many.
func (s *Store) PruneAudit(age time.Duration) (int, error) {
	res, err := s.db.Exec(`DELETE FROM audit WHERE time < ?`, now()-int64(age/time.Second))
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return int(n), nil
}
