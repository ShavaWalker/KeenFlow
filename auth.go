package main

import (
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

const sessionLifetime = 30 * 24 * time.Hour
const maxSessions = 16

type sessionStore struct {
	Credential string               `json:"credential"`
	Sessions   map[string]time.Time `json:"sessions"`
}

func (p *panel) sessionCookieName() string {
	if p.trial {
		return "keenflow_trial"
	}
	return "keenflow_admin"
}

func (p *panel) sessionCredential() string {
	return sum([]byte("keenflow-sessions-v1:" + p.password))
}

func (p *panel) loadSessions() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	b, err := os.ReadFile(filepath.Join(p.data, "sessions.json"))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	var store sessionStore
	if err := json.Unmarshal(b, &store); err != nil {
		return err
	}
	if store.Credential != p.sessionCredential() || len(store.Sessions) > maxSessions {
		return nil
	}
	now := time.Now()
	for key, expires := range store.Sessions {
		decoded, err := hex.DecodeString(key)
		if err == nil && len(decoded) == 32 && expires.After(now) && !expires.After(now.Add(sessionLifetime)) {
			p.sessions[key] = expires
		}
	}
	return nil
}

func (p *panel) saveSessionsLocked(sessions map[string]time.Time) error {
	if p.trial || p.demo {
		return nil
	}
	b, err := json.Marshal(sessionStore{Credential: p.sessionCredential(), Sessions: sessions})
	if err != nil {
		return err
	}
	return atomic(filepath.Join(p.data, "sessions.json"), b, 0600)
}

func (p *panel) authorize(w http.ResponseWriter, r *http.Request, op, pwd string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	now := time.Now()
	for key, expires := range p.sessions {
		if !expires.After(now) {
			delete(p.sessions, key)
		}
	}
	cookie := &http.Cookie{Name: p.sessionCookieName(), Path: "/api/", HttpOnly: true, Secure: r.TLS != nil, SameSite: http.SameSiteStrictMode}
	if op == "login" {
		if now.Sub(p.lastAttempt) < time.Second {
			return false
		}
		p.lastAttempt = now
		if subtle.ConstantTimeCompare([]byte(sum([]byte(pwd))), []byte(p.password)) != 1 {
			return false
		}
		next := make(map[string]time.Time, len(p.sessions)+1)
		for key, expires := range p.sessions {
			next[key] = expires
		}
		if len(next) >= maxSessions {
			var oldest string
			for key, expires := range next {
				if oldest == "" || expires.Before(next[oldest]) {
					oldest = key
				}
			}
			delete(next, oldest)
		}
		lifetime := sessionLifetime
		if p.trial {
			lifetime = time.Hour
		}
		cookie.Value = random(32)
		next[sum([]byte(cookie.Value))] = now.Add(lifetime)
		if err := p.saveSessionsLocked(next); err != nil {
			log.Printf("Не удалось сохранить сессию: %v", err)
			return false
		}
		p.sessions = next
		cookie.MaxAge = int(lifetime / time.Second)
		cookie.Expires = now.Add(lifetime).UTC()
		http.SetCookie(w, cookie)
		return true
	}
	c, err := r.Cookie(cookie.Name)
	if err != nil {
		return false
	}
	key := sum([]byte(c.Value))
	if _, ok := p.sessions[key]; !ok {
		return false
	}
	if op == "logout" {
		next := make(map[string]time.Time, len(p.sessions)-1)
		for k, expires := range p.sessions {
			if k != key {
				next[k] = expires
			}
		}
		if err := p.saveSessionsLocked(next); err != nil {
			log.Printf("Не удалось завершить сессию: %v", err)
			return false
		}
		p.sessions = next
		cookie.MaxAge = -1
		cookie.Expires = time.Unix(1, 0).UTC()
		http.SetCookie(w, cookie)
	}
	return true
}
