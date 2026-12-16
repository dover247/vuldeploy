package store

import (
	"os"
	"testing"

	"golang.org/x/crypto/bcrypt"
)

// Production-strength password hashing makes the tests far too slow.
func TestMain(m *testing.M) {
	HashCost = bcrypt.MinCost
	os.Exit(m.Run())
}
