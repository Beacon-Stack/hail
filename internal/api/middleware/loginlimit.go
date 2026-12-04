package middleware

import (
	"sync"
	"time"

	"golang.org/x/time/rate"
)

// Sign-in throttling. Each sign-in started is a request to plex.tv and a
// little memory held for fifteen minutes, so one address may not start
// them without limit.
const (
	// loginBurst attempts are allowed at once per client address...
	loginBurst = 10
	// ...then one more every loginRefill.
	loginRefill = 6 * time.Second
	// limiterIdle is how long an address's limiter is kept after its last
	// attempt.
	limiterIdle = 30 * time.Minute
)

type loginLimiter struct {
	now func() time.Time

	mu      sync.Mutex
	clients map[string]*clientLimit
}

type clientLimit struct {
	lim      *rate.Limiter
	lastSeen time.Time
}

func newLoginLimiter(now func() time.Time) *loginLimiter {
	return &loginLimiter{
		now:     now,
		clients: make(map[string]*clientLimit),
	}
}

// allow reports whether addr may attempt a login now. When it may not, it
// also returns how long until the next attempt is allowed.
func (l *loginLimiter) allow(addr string) (bool, time.Duration) {
	now := l.now()
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.clients) > 1024 {
		for k, c := range l.clients {
			if now.Sub(c.lastSeen) > limiterIdle {
				delete(l.clients, k)
			}
		}
	}
	c, ok := l.clients[addr]
	if !ok {
		c = &clientLimit{lim: rate.NewLimiter(rate.Every(loginRefill), loginBurst)}
		l.clients[addr] = c
	}
	c.lastSeen = now
	r := c.lim.ReserveN(now, 1)
	if d := r.DelayFrom(now); d > 0 {
		r.CancelAt(now)
		return false, d
	}
	return true, 0
}
