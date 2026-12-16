package cli

import (
	"os"
	"testing"

	"golang.org/x/crypto/bcrypt"

	"github.com/dover247/vuldeploy/internal/store"
)

// Production-strength password hashing makes the tests far too slow.
func TestMain(m *testing.M) {
	store.HashCost = bcrypt.MinCost
	os.Exit(m.Run())
}
