package store

// The password policy for new and changed passwords (ASVS 2.1): 12 to 72
// bytes, not a common password and not the username. Stored hashes made
// under an older policy keep working.

import (
	_ "embed"
	"strings"
)

// MinPassword and MaxPassword bound a password's length in bytes; bcrypt
// reads 72 bytes at most.
const (
	MinPassword = 12
	MaxPassword = 72
)

//go:embed common-passwords.txt
var commonPasswordList string

var commonPasswords = func() map[string]bool {
	m := map[string]bool{}
	for _, line := range strings.Split(commonPasswordList, "\n") {
		if line = strings.TrimSpace(line); line != "" && !strings.HasPrefix(line, "#") {
			m[strings.ToLower(line)] = true
		}
	}
	return m
}()

// checkPassword applies the policy to a new password. username may be ""
// when it is not known.
func checkPassword(username, password string) error {
	if len(password) < MinPassword {
		return inputf("password: at least %d characters", MinPassword)
	}
	if len(password) > MaxPassword {
		return inputf("password: at most %d characters", MaxPassword)
	}
	lower := strings.ToLower(password)
	if commonPasswords[lower] || strings.Count(lower, lower[:1]) == len(lower) {
		return inputf("password: too common; choose another")
	}
	if username != "" && strings.Contains(lower, strings.ToLower(username)) {
		return inputf("password: must not contain the username")
	}
	return nil
}

// CheckNewPassword reports whether password may be set for username.
func CheckNewPassword(username, password string) error { return checkPassword(username, password) }
