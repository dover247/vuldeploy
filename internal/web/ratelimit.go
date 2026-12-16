package web

// The API rate limit: a token bucket per user, in memory. Endpoints that
// start a docker process on each call have a second, tighter bucket.

import (
	"math"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/dover247/vuldeploy/internal/store"
)

// rate is a token bucket's refill rate per second and its size.
type rate struct {
	perSec float64
	burst  float64
}

// apiRates are the buckets: all API requests, and those in dockerRoutes.
// Admins get more.
var apiRates = struct {
	user, admin, dockerUser, dockerAdmin rate
}{
	user:        rate{10, 60},
	admin:       rate{20, 120},
	dockerUser:  rate{1, 15},
	dockerAdmin: rate{5, 50},
}

// dockerRoutes start docker or docker compose on each call, or queue a job
// that does.
var dockerRoutes = map[string]bool{
	"GET /api/overview":                  true,
	"GET /api/envs/{id}":                 true,
	"GET /api/envs/{id}/readme":          true,
	"GET /api/labs":                      true,
	"GET /api/labs/{project}/logs":       true,
	"GET /api/labs/{project}/reveal":     true,
	"POST /api/labs/{project}/extend":    true,
	"GET /api/hosts":                     true,
	"GET /api/resources":                 true,
	"POST /api/actions/{action}":         true,
	"POST /api/admin/users/{id}/contain": true,
	"GET /api/admin/users":               true,
}

type bucket struct {
	tokens float64
	last   time.Time
}

type limiter struct {
	mu sync.Mutex
	m  map[string]*bucket
}

func newLimiter() *limiter { return &limiter{m: map[string]*bucket{}} }

// take spends a token from the bucket key; if it is empty it returns how
// long until there is one.
func (l *limiter) take(key string, r rate) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	b := l.m[key]
	if b == nil {
		if len(l.m) >= maxTracked {
			for k, x := range l.m {
				if now.Sub(x.last) > time.Hour {
					delete(l.m, k)
				}
			}
			if len(l.m) >= maxTracked {
				clear(l.m)
			}
		}
		b = &bucket{tokens: r.burst, last: now}
		l.m[key] = b
	}
	b.tokens = math.Min(r.burst, b.tokens+now.Sub(b.last).Seconds()*r.perSec)
	b.last = now
	if b.tokens >= 1 {
		b.tokens--
		return true, 0
	}
	return false, time.Duration((1 - b.tokens) / r.perSec * float64(time.Second))
}

// rateLimit applies the API rate limit to a logged-in user's request. When
// it refuses, it answers 429 with Retry-After and returns false.
func (s *Server) rateLimit(w http.ResponseWriter, r *http.Request, u *store.User) bool {
	general, heavy := apiRates.user, apiRates.dockerUser
	if u.IsAdmin() {
		general, heavy = apiRates.admin, apiRates.dockerAdmin
	}
	id := strconv.FormatInt(u.ID, 10)
	scope := "api"
	ok, wait := s.limiter.take("api:"+id, general)
	if ok && dockerRoutes[r.Pattern] {
		scope = "docker"
		ok, wait = s.limiter.take("docker:"+id, heavy)
	}
	if ok {
		return true
	}
	secs := max(1, int(math.Ceil(wait.Seconds())))
	if !s.rateLimited("api-rate:"+scope+":"+id, time.Minute) {
		s.event(r, Event{Name: "ratelimit.hit", Result: Denied, Reason: "rate_limit", Status: http.StatusTooManyRequests,
			Detail: map[string]any{"scope": scope, "retry_after": secs}})
	}
	w.Header().Set("Retry-After", strconv.Itoa(secs))
	writeErr(w, http.StatusTooManyRequests, "too many requests; try again in %d s", secs)
	return false
}
