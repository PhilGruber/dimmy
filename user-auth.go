package main

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	_ "embed"
	"encoding/base64"
	"errors"
	"fmt"
	"html/template"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/crypto/argon2"
)

const (
	loginPath         = "/login"
	sessionCookieName = "dimmy_session"
	sessionCookieAge  = 400 * 24 * time.Hour

	passwordSaltSize    = 16
	passwordHashSize    = 32
	passwordMemoryKiB   = 19 * 1024
	passwordIterations  = 2
	passwordParallelism = 1
)

//go:embed html/login.html
var loginHTML string

var loginTemplate = template.Must(template.New("login").Parse(loginHTML))

// loadSessionKey publishes a complete key without replacing a key created by
// another daemon starting with the same configuration.
func loadSessionKey(filename string) ([]byte, error) {
	key, err := os.ReadFile(filename)
	if errors.Is(err, os.ErrNotExist) {
		temp, err := os.CreateTemp(filepath.Dir(filename), ".dimmy-session-key-*")
		if err != nil {
			return nil, err
		}
		defer os.Remove(temp.Name())
		key := make([]byte, sha256.Size)
		_, _ = rand.Read(key)
		_, writeErr := temp.Write(key)
		closeErr := temp.Close()
		if err := errors.Join(writeErr, closeErr); err != nil {
			return nil, err
		}
		if err := os.Link(temp.Name(), filename); err != nil && !errors.Is(err, os.ErrExist) {
			return nil, err
		}
		key, err = os.ReadFile(filename)
		if err != nil {
			return nil, err
		}
		return validateSessionKey(key)
	}
	if err != nil {
		return nil, err
	}
	return validateSessionKey(key)
}

func validateSessionKey(key []byte) ([]byte, error) {
	if len(key) != sha256.Size {
		return nil, errors.New("invalid session key length")
	}
	return key, nil
}

type userAuth struct {
	passwordSalt [passwordSaltSize]byte
	passwordHash []byte
	sessionToken string
	attempts     *authAttempts
}

func requireUserPassword(next http.Handler, password, configFile string) (http.Handler, error) {
	if password == "" {
		return next, nil
	}
	key, err := loadSessionKey(configFile + ".session-key")
	if err != nil {
		return nil, fmt.Errorf("load browser session key: %w", err)
	}

	auth := userAuth{attempts: &authAttempts{}}
	mac := hmac.New(sha256.New, key)
	// Derive a per-installation salt so cookies survive daemon restarts.
	mac.Write([]byte("dimmy password salt"))
	copy(auth.passwordSalt[:], mac.Sum(nil))
	auth.passwordHash = hashPassword(password, auth.passwordSalt[:])

	mac.Reset()
	mac.Write([]byte("dimmy session token"))
	mac.Write(auth.passwordHash)
	auth.sessionToken = base64.RawURLEncoding.EncodeToString(mac.Sum(nil))

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")

		if r.URL.Path == loginPath {
			auth.login(w, r)
			return
		}

		cleanPath := path.Clean(r.URL.Path)
		isAPI := cleanPath == "/api" || strings.HasPrefix(cleanPath, "/api/")
		if cookie, err := r.Cookie(sessionCookieName); err == nil &&
			subtle.ConstantTimeCompare([]byte(cookie.Value), []byte(auth.sessionToken)) == 1 {
			if !isAPI && !strings.HasPrefix(cleanPath, "/assets/") && r.Method == http.MethodGet {
				auth.remember(w, r)
			}
			next.ServeHTTP(w, r)
			return
		}

		if isAPI {
			valid, retry := auth.attempts.verify(r.RemoteAddr, time.Now(), func() bool {
				username, password, ok := r.BasicAuth()
				return ok && username == "dimmy" && auth.matchesPassword(password)
			})
			if rejectThrottledAuth(w, retry) {
				return
			}
			if valid {
				next.ServeHTTP(w, r)
				return
			}
			w.Header().Set("WWW-Authenticate", `Basic realm="Dimmy", charset="UTF-8"`)
			http.Error(w, "Dimmy password required", http.StatusUnauthorized)
			return
		}

		location := loginPath
		if r.Method == http.MethodGet || r.Method == http.MethodHead {
			location += "?" + url.Values{"next": {r.URL.RequestURI()}}.Encode()
		}
		http.Redirect(w, r, location, http.StatusSeeOther)
	}), nil
}

func hashPassword(password string, salt []byte) []byte {
	return argon2.IDKey([]byte(password), salt, passwordIterations, passwordMemoryKiB, passwordParallelism, passwordHashSize)
}

func (a userAuth) matchesPassword(password string) bool {
	hash := hashPassword(password, a.passwordSalt[:])
	return subtle.ConstantTimeCompare(hash, a.passwordHash) == 1
}

func (a userAuth) remember(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    a.sessionToken,
		Path:     "/",
		Expires:  time.Now().Add(sessionCookieAge),
		MaxAge:   int(sessionCookieAge / time.Second),
		HttpOnly: true,
		Secure:   r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https"),
		SameSite: http.SameSiteLaxMode,
	})
}

func (a userAuth) login(w http.ResponseWriter, r *http.Request) {
	next := loginDestination(r.URL.Query().Get("next"))
	status := http.StatusOK
	switch r.Method {
	case http.MethodGet, http.MethodHead:
	case http.MethodPost:
		formErr := r.ParseForm()
		valid, retry := a.attempts.verify(r.RemoteAddr, time.Now(), func() bool {
			return formErr == nil && a.matchesPassword(r.PostForm.Get("password"))
		})
		if rejectThrottledAuth(w, retry) {
			return
		}
		if formErr != nil {
			http.Error(w, "Could not read login form", http.StatusBadRequest)
			return
		}
		next = loginDestination(r.PostForm.Get("next"))
		if valid {
			a.remember(w, r)
			http.Redirect(w, r, next, http.StatusSeeOther)
			return
		}
		status = http.StatusUnauthorized
	default:
		w.Header().Set("Allow", "GET, HEAD, POST")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_ = loginTemplate.Execute(w, struct {
		Next              string
		IncorrectPassword bool
	}{next, status == http.StatusUnauthorized})
}

func loginDestination(value string) string {
	dest, err := url.ParseRequestURI(value)
	if err != nil || !strings.HasPrefix(dest.Path, "/") || strings.HasPrefix(dest.Path, "//") ||
		strings.ContainsAny(dest.Path, "\\\r\n\t") || path.Clean(dest.Path) == loginPath || dest.IsAbs() {
		return "/"
	}
	return dest.RequestURI()
}
