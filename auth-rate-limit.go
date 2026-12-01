package main

import (
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"sync"
	"time"
)

const (
	authFailureLimit  = 10
	authFailureWindow = time.Minute
	authMaxPeers      = 4096
)

type authFailures struct {
	count   int
	expires time.Time
}

type authAttempts struct {
	mu        sync.Mutex
	peers     map[string]authFailures
	nextSweep time.Time
}

func authPeer(remoteAddr string) string {
	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		host = remoteAddr
	}
	if addr, err := netip.ParseAddr(host); err == nil {
		addr = addr.Unmap().WithZone("")
		if addr.Is6() {
			return netip.PrefixFrom(addr, 64).Masked().String()
		}
		return addr.String()
	}
	return host
}

// verify checks the limit before validating credentials, and counts only failures.
// The lock prevents concurrent guesses from exceeding the remaining allowance.
func (a *authAttempts) verify(remoteAddr string, now time.Time, checkPassword func() bool) (bool, time.Duration) {
	peer := authPeer(remoteAddr)
	a.mu.Lock()
	defer a.mu.Unlock()

	if a.peers == nil {
		a.peers = make(map[string]authFailures)
	}
	if !now.Before(a.nextSweep) {
		for key, failures := range a.peers {
			if !now.Before(failures.expires) {
				delete(a.peers, key)
			}
		}
		a.nextSweep = now.Add(authFailureWindow)
	}

	failures, tracked := a.peers[peer]
	if !tracked && len(a.peers) >= authMaxPeers {
		// New peers share an overflow bucket until expired entries are removed.
		peer = ""
		failures = a.peers[peer]
	}
	if !now.Before(failures.expires) {
		failures = authFailures{expires: now.Add(authFailureWindow)}
	}
	if failures.count >= authFailureLimit {
		return false, failures.expires.Sub(now)
	}
	if checkPassword() {
		return true, 0
	}
	failures.count++
	a.peers[peer] = failures
	return false, 0
}

func rejectThrottledAuth(w http.ResponseWriter, retry time.Duration) bool {
	if retry <= 0 {
		return false
	}
	seconds := (retry + time.Second - 1) / time.Second
	w.Header().Set("Retry-After", strconv.Itoa(int(seconds)))
	http.Error(w, "Too many authentication attempts. Please try again later.", http.StatusTooManyRequests)
	return true
}
