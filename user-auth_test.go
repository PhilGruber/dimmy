package main

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/PhilGruber/dimmy/core"
	"github.com/stretchr/testify/require"
)

func TestUserPasswordProtection(t *testing.T) {
	const password = "correct: password=example"
	const destination = "/dashboard/default?example=1"
	configFile := filepath.Join(t.TempDir(), "dimmyd.conf.yaml")
	server := &Server{channel: make(chan core.SwitchRequest, 1)}
	routes := server.routes("html")
	withPassword := func(password string) http.Handler {
		t.Helper()
		handler, err := requireUserPassword(routes, password, configFile)
		require.NoError(t, err)
		return newHTTPServer(":0", handler).Handler
	}
	handler := withPassword(password)
	send := func(method, path string, form url.Values, cookie *http.Cookie) *httptest.ResponseRecorder {
		t.Helper()
		request := httptest.NewRequest(method, "https://dimmy.example"+path, strings.NewReader(form.Encode()))
		if form != nil {
			request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
		if cookie != nil {
			request.AddCookie(cookie)
		}
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		return response
	}

	for _, path := range []string{"/", destination, "/devices", "/assets/dashboard.js", "/sensor-history"} {
		response := send(http.MethodGet, path, nil, nil)
		require.Equal(t, http.StatusSeeOther, response.Code)
		location, err := url.Parse(response.Header().Get("Location"))
		require.NoError(t, err)
		require.Equal(t, "/login", location.Path)
		require.Equal(t, path, location.Query().Get("next"))
	}
	for _, path := range []string{"/api/status", "/api/rules", "/api/sensor-history/device/sensor"} {
		require.Equal(t, http.StatusUnauthorized, send(http.MethodGet, path, nil, nil).Code)
	}
	require.Equal(t, http.StatusUnauthorized, send(http.MethodPost, "/api/switch", nil, nil).Code)
	require.Equal(t, http.StatusSeeOther, send(http.MethodPost, "/", nil, nil).Code)
	require.Empty(t, server.channel)

	login := send(http.MethodGet, "/login?next="+url.QueryEscape(destination), nil, nil)
	require.Equal(t, http.StatusOK, login.Code)
	require.Contains(t, login.Body.String(), `type="password"`)
	require.Contains(t, login.Body.String(), destination)

	wrongPassword := send(http.MethodPost, "/login", url.Values{"password": {"incorrect"}}, nil)
	require.Equal(t, http.StatusUnauthorized, wrongPassword.Code)
	require.Empty(t, wrongPassword.Result().Cookies())

	signedIn := send(http.MethodPost, "/login", url.Values{"password": {password}, "next": {destination}}, nil)
	require.Equal(t, http.StatusSeeOther, signedIn.Code)
	require.Equal(t, destination, signedIn.Header().Get("Location"))
	cookies := signedIn.Result().Cookies()
	require.Len(t, cookies, 1)
	cookie := cookies[0]
	require.True(t, cookie.HttpOnly)
	require.True(t, cookie.Secure)
	require.Equal(t, http.SameSiteLaxMode, cookie.SameSite)
	require.Equal(t, "/", cookie.Path)
	require.Positive(t, cookie.MaxAge)
	require.Equal(t, http.StatusOK, send(http.MethodGet, "/api/status", nil, cookie).Code)
	require.Equal(t, http.StatusOK, send(http.MethodGet, "/assets/dashboard.js", nil, cookie).Code)
	require.NotEmpty(t, send(http.MethodGet, destination, nil, cookie).Result().Cookies())

	info, err := os.Stat(configFile + ".session-key")
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0o600), info.Mode().Perm())
	handler = withPassword(password)
	require.Equal(t, http.StatusOK, send(http.MethodGet, "/api/status", nil, cookie).Code)
	handler = withPassword("new password")
	require.Equal(t, http.StatusUnauthorized, send(http.MethodGet, "/api/status", nil, cookie).Code)

	handler = withPassword("")
	require.Equal(t, http.StatusOK, send(http.MethodGet, "/api/status", nil, nil).Code)
}

func TestUserPasswordAPIRequests(t *testing.T) {
	const password = "correct: password=example"
	server := &Server{channel: make(chan core.SwitchRequest, 1)}
	handler, err := requireUserPassword(server.routes("html"), password, filepath.Join(t.TempDir(), "config"))
	require.NoError(t, err)
	handler = newHTTPServer(":0", handler).Handler

	for _, tc := range []struct {
		password string
		status   int
	}{
		{"", http.StatusUnauthorized},
		{"wrong password", http.StatusUnauthorized},
		{password, http.StatusOK},
	} {
		request := httptest.NewRequest(http.MethodPost, "/api/switch", strings.NewReader(`{"device":"lamp","key":"power","value":"100"}`))
		if tc.password != "" {
			request.SetBasicAuth("dimmy", tc.password)
		}
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		require.Equal(t, tc.status, response.Code)
		if tc.status == http.StatusUnauthorized {
			require.Contains(t, response.Header().Get("WWW-Authenticate"), "Basic")
			require.Empty(t, server.channel)
		}
	}
	require.Len(t, server.channel, 1)
	require.Equal(t, "lamp", (<-server.channel).Device)
}

func TestLoginRedirectStaysOnDimmy(t *testing.T) {
	for _, value := range []string{
		"https://other.example/redirect",
		"http:/other.example/redirect",
		"//other.example/redirect",
		"/%2fother.example/redirect",
		"/\\other.example/redirect",
		"/login",
	} {
		require.Equal(t, "/", loginDestination(value))
	}
	require.Equal(t, "/dashboard/default?example=1", loginDestination("/dashboard/default?example=1"))
}
