package express

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestSharedPrefixLifecycle(t *testing.T) {
	s, h := fixture(t)
	cfg := s.cfg
	cfg.Minimum, cfg.LinkLimit, cfg.CustomLimit = 0, 3, 1
	cfg.Forwarding = []ForwardRule{{Path: "/v1", Enabled: true, Daily: 1}, {Path: "/v2", Enabled: true}, {Path: "/api", Enabled: true}}
	s.activate(cfg, SettingsRow{Revision: 1})
	login := func(key string) *http.Cookie {
		return apiRequest(t, h, "/api/user/login", `{"key":"`+key+`"}`, nil, 204).Cookies()[0]
	}
	owner, other, limited := login("sk-userAAAA"), login("sk-userBBBB"), login("sk-limitedA")
	edit := func(path, body string, cookie *http.Cookie, want int) Profile {
		t.Helper()
		resp := apiRequest(t, h, "/api/user/"+path, body, cookie, want)
		defer resp.Body.Close()
		var out struct{ Profile Profile }
		if want == 200 {
			if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
				t.Fatal(err)
			}
		}
		return out.Profile
	}
	auth := func(path, key string, want int) {
		t.Helper()
		req := httptest.NewRequest("GET", "/internal/auth", nil)
		req.Header.Set("X-Gateway-Secret", s.gateway)
		req.Header.Set("X-Original-URI", path)
		req.Header.Set("X-Original-Method", "GET")
		req.Header.Set("Authorization", "Bearer "+key)
		out := httptest.NewRecorder()
		h.ServeHTTP(out, req)
		if out.Code != want {
			t.Fatalf("%s: got %d, want %d", path, out.Code, want)
		}
	}
	edit("links", `{"prefix":"admin"}`, owner, 400)
	edit("links", `{"prefix":"myapp"}`, limited, 403)
	p := edit("links", `{"prefix":"myapp"}`, owner, 200)
	if len(p.Links) != 2 || !p.Links[1].Active || p.Links[1].Base != cfg.PublicURL+"/myapp/" {
		t.Fatalf("incorrect link issuance: %+v", p.Links)
	}
	first := "/" + p.Links[0].Route
	edit("links", `{"prefix":"myapp"}`, other, 409)
	edit("links", `{"prefix":"second"}`, owner, 409)
	edit("reset", `{"route":"myapp","prefix":"myapp"}`, owner, 409)
	edit("reset", `{"route":"myapp"}`, other, 409)
	edit("links/delete", `{"route":"myapp"}`, other, 409)
	edit("links", `{}`, owner, 200)
	edit("links", `{}`, owner, 409)
	auth("/myapp/v1/models", "sk-userBBBB", 403)
	auth("/myapp/models", "sk-limitedA", 204)
	auth(first+"/v1/models", "sk-userAAAA", 429)
	auth("/myapp/v2/models", "sk-userAAAA", 204)
	auth("/myapp/api/user/self", "sk-userAAAA", 204)
	auth("/myapp/api/usage/token/", "sk-userBBBB", 403)
	auth("/myapp/api/usage/token/", "sk-userAAAA", 204)
	auth("/myapp/v1/dashboard/billing/usage", "sk-limitedA", 204)
	p = edit("reset", `{"route":"myapp","prefix":"renamed"}`, owner, 200)
	if p.Membership.DailyUsed != 3 || p.PathUsage[0].DailyUsed != 1 || p.PathUsage[1].DailyUsed != 1 || p.PathUsage[2].DailyUsed != 1 {
		t.Fatalf("unexpected accounting: %+v", p.PathUsage)
	}
	edit("reset", `{"route":"renamed","prefix":"again"}`, owner, 409)
	for _, suffix := range []string{"/v1/models", "/v2/models", "/api/user/self"} {
		auth("/myapp"+suffix, "sk-userAAAA", 404)
	}
	auth("/renamed/v2/models", "sk-userAAAA", 204)
	auth(first+"/v2/models", "sk-userAAAA", 204)
	s.activate(s.cfg, SettingsRow{Revision: 2})
	auth("/renamed/v1/models", "sk-userAAAA", 403)
	// A suspended name is still exclusive when another account is eligible.
	cfg.HigherTiers = []Tier{{Minimum: 100, LinkLimit: 1}}
	s.activate(cfg, SettingsRow{Revision: 3})
	edit("links", `{"prefix":"renamed"}`, other, 409)
	cfg.HigherTiers = nil
	s.activate(cfg, SettingsRow{Revision: 4})
	auth("/renamed/v1/models", "sk-userAAAA", 429)
	auth("/renamed/v2/models", "sk-userAAAA", 204)
	p = edit("links/delete", `{"route":"`+p.Links[0].Route+`"}`, owner, 200)
	if p.Base != cfg.PublicURL+"/renamed/" {
		t.Fatal("deleting the first link must promote the next one")
	}
	auth(first+"/v2/models", "sk-userAAAA", 404)
	if _, err := s.changeAs(t.Context(), Identity{UID: 41}, "admin_reset", nil, 1); err != nil {
		t.Fatal(err)
	}
	edit("me", "", owner, 401)
	for _, link := range p.Links {
		auth("/"+link.Route+"/v2/models", "sk-userAAAA", 404)
	}
}

func TestConcurrentLinkLimit(t *testing.T) {
	s, h := fixture(t)
	cfg := s.cfg
	cfg.LinkLimit = 2
	s.activate(cfg, SettingsRow{Revision: 1})
	cookie := apiRequest(t, h, "/api/user/login", `{"key":"sk-userAAAA"}`, nil, 204).Cookies()[0]
	var accepted atomic.Int32
	var wg sync.WaitGroup
	for range 6 {
		wg.Go(func() {
			req := httptest.NewRequest("POST", "/api/user/links", strings.NewReader("{}"))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("X-UriExpress", "1")
			req.AddCookie(cookie)
			out := httptest.NewRecorder()
			h.ServeHTTP(out, req)
			switch out.Code {
			case 200:
				accepted.Add(1)
			case 409:
			default:
				t.Errorf("create returned %d", out.Code)
			}
		})
	}
	wg.Wait()
	if accepted.Load() != 1 {
		t.Fatalf("%d creations for a single slot", accepted.Load())
	}
}

func TestLegacyLinkImport(t *testing.T) {
	db, cache := testStorage(t)
	cfg, err := LoadConfig("../../config.example.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&Account{}); err != nil {
		t.Fatal(err)
	}
	route, reset := token(16), time.Now().UTC().Truncate(time.Second)
	if err := db.Create(&Account{UID: 41, Route: &route, ResetAt: &reset, DayCount: 27}).Error; err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if _, err := New(db, cache, cfg, strings.Repeat("g", 32), strings.Repeat("s", 32), "admin", "password-test"); err != nil {
			t.Fatal(err)
		}
	}
	links, err := accountLinks(db, 41)
	if err != nil || len(links) != 1 || links[0].Route != route || links[0].ResetAt == nil || !links[0].ResetAt.Equal(reset) {
		t.Fatalf("legacy route not preserved: %+v %v", links, err)
	}
	var a Account
	if err := db.First(&a, 41).Error; err != nil || a.DayCount != 27 {
		t.Fatal("lost accumulated usage", err)
	}
}
