package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPersistentSessions(t *testing.T) {
	dir := t.TempDir()
	password := sum([]byte("test-password"))
	newPanel := func() *panel {
		return &panel{data: dir, password: password, sessions: map[string]time.Time{}}
	}
	p := newPanel()
	request := func(cookie *http.Cookie) *http.Request {
		r := httptest.NewRequest("POST", "https://192.168.1.1/api/files", nil)
		if cookie != nil {
			r.AddCookie(cookie)
		}
		return r
	}
	login := func() *http.Cookie {
		p.lastAttempt = time.Time{}
		w := httptest.NewRecorder()
		if !p.authorize(w, request(nil), "login", "test-password") {
			t.Fatal("login failed")
		}
		return w.Result().Cookies()[0]
	}
	cookie := login()
	other := login()
	if cookie.MaxAge != int(sessionLifetime/time.Second) || cookie.Expires.IsZero() || !cookie.HttpOnly || !cookie.Secure || cookie.SameSite != http.SameSiteStrictMode {
		t.Fatal("invalid session cookie")
	}
	b, err := os.ReadFile(filepath.Join(dir, "sessions.json"))
	if err != nil || strings.Contains(string(b), cookie.Value) || strings.Contains(string(b), other.Value) {
		t.Fatal("session tokens must be stored as hashes")
	}
	p = newPanel()
	if err := p.loadSessions(); err != nil || !p.authorize(httptest.NewRecorder(), request(cookie), "files", "") {
		t.Fatal("session did not survive restart", err)
	}
	if _, err := p.api("changePassword", requestWithSessionKey("new-password-123", cookie)); err != nil {
		t.Fatal(err)
	}
	if p.authorize(httptest.NewRecorder(), request(other), "files", "") || !p.authorize(httptest.NewRecorder(), request(cookie), "files", "") {
		t.Fatal("password change must revoke other sessions")
	}
	if !p.authorize(httptest.NewRecorder(), request(cookie), "logout", "") {
		t.Fatal("logout failed")
	}
	password = sum([]byte("new-password-123"))
	p = newPanel()
	if err := p.loadSessions(); err != nil || p.authorize(httptest.NewRecorder(), request(cookie), "files", "") {
		t.Fatal("logged-out session survived restart", err)
	}
}

func requestWithSessionKey(password string, cookie *http.Cookie) request {
	return request{NewPassword: password, sessionKey: sum([]byte(cookie.Value))}
}

func TestSessionStoreRejectsOldCredentialsAndExpiredSessions(t *testing.T) {
	dir := t.TempDir()
	p := &panel{data: dir, password: sum([]byte("old-password")), sessions: map[string]time.Time{
		sum([]byte("expired")): time.Now().Add(-time.Minute),
		sum([]byte("valid")):   time.Now().Add(time.Hour),
	}}
	if err := p.saveSessionsLocked(p.sessions); err != nil {
		t.Fatal(err)
	}
	p.sessions = map[string]time.Time{}
	if err := p.loadSessions(); err != nil || len(p.sessions) != 1 {
		t.Fatal("expired session loaded", err)
	}
	p.password = sum([]byte("reset-password"))
	p.sessions = map[string]time.Time{}
	if err := p.loadSessions(); err != nil || len(p.sessions) != 0 {
		t.Fatal("sessions survived password reset", err)
	}
}

func TestLoginRequiresWritableSessionStore(t *testing.T) {
	p := &panel{data: filepath.Join(t.TempDir(), "missing"), password: sum([]byte("test-password")), sessions: map[string]time.Time{}}
	w := httptest.NewRecorder()
	r := httptest.NewRequest("POST", "https://192.168.1.1/api/login", nil)
	if p.authorize(w, r, "login", "test-password") || len(w.Result().Cookies()) != 0 || len(p.sessions) != 0 {
		t.Fatal("login succeeded without persistent session storage")
	}
}
