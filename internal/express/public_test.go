package express

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync/atomic"
	"testing"
)

func TestPublicReadPolicy(t *testing.T) {
	s, h := fixture(t)
	admin := apiRequest(t, h, "/api/admin/login", `{"username":"admin","password":"password-test"}`, nil, 204).Cookies()[0]
	v := s.cfg.settings()
	v.PublicEndpoints.Enabled = true
	save := func(password string, status int) {
		t.Helper()
		b, err := json.Marshal(map[string]any{"revision": 0, "values": v, "password": password})
		if err != nil {
			t.Fatal(err)
		}
		apiRequest(t, h, "/api/admin/settings", string(b), admin, status)
	}
	for _, path := range []string{"/api/usage/token/", "/api/log/token", "/api/user/self", "/api/*", "/api/status/test"} {
		v.PublicEndpoints.Paths = []string{path}
		save("password-test", 400)
	}
	v.PublicEndpoints.Paths = []string{"/api/status"}
	save("", 403)
	v.Forwarding = []ForwardRule{{Path: "/api", Enabled: true}}
	save("password-test", 200)
	if err := s.loadSettings(); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(s.active.Load().publicPaths(), []string{"/api/status"}) {
		t.Fatal("saved public rules did not survive a reload")
	}
	if err := s.db.First(&Event{}, "action = ? AND detail LIKE ?", "settings_save", "%public_endpoints%").Error; err != nil {
		t.Fatal("public access change missing from audit log", err)
	}
}

func TestPublicCacheChecksTheLink(t *testing.T) {
	var hits atomic.Int32
	s, h := fixtureWithOrigin(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.Path != "/api/status" || r.Header.Get("Authorization") != "" {
			t.Error("unexpected public upstream request")
		}
		fmt.Fprintf(w, `{"success":true,"visit":%d}`, hits.Add(1))
	}))
	cfg := s.cfg
	cfg.Forwarding = []ForwardRule{{Path: "/api", Enabled: true}}
	cfg.PublicEndpoints.Enabled = true
	s.activate(cfg, SettingsRow{Revision: 1})
	used := cfg.threshold()
	a, err := s.change(t.Context(), Identity{UID: 41, Used: &used}, "bind", nil)
	if err != nil || a.Route == nil {
		t.Fatal("failed to create a test link", err)
	}
	read := func(route, path string, status int) {
		t.Helper()
		req := httptest.NewRequest("GET", "/internal/public", nil)
		req.Header.Set("X-Gateway-Secret", s.gateway)
		req.Header.Set("X-Original-URI", "/"+route+path)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != status {
			t.Fatalf("%s: got %d, want %d", path, w.Code, status)
		}
	}
	old := *a.Route
	read(old, "/api/status", 200)
	read(old, "/api/status", 200)
	read(old, "/api/status?key=ignored", 400)
	read(old, "/api/status?version=1", 200)
	if hits.Load() != 2 {
		t.Fatal("a query string shared the public cache")
	}
	next, err := s.changeAs(t.Context(), Identity{UID: 41}, "admin_reset", nil, 1)
	if err != nil || next.Route == nil {
		t.Fatal(err)
	}
	read(old, "/api/status", 404)
	read(*next.Route, "/api/status", 200)
	if next.DayCount != 0 || next.APIDay != 0 || hits.Load() != 2 {
		t.Fatal("public reads charged the account or failed to reuse cached data")
	}
	if _, err = s.changeAs(t.Context(), Identity{UID: 41}, "block", nil, 1); err != nil {
		t.Fatal(err)
	}
	read(*next.Route, "/api/status", 403)
	cfg.Forwarding = []ForwardRule{{Path: "/v1", Enabled: true}}
	s.activate(cfg, SettingsRow{Revision: 2})
	read(*next.Route, "/api/status", 404)
}
