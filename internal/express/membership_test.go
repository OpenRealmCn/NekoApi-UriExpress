package express

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestMembershipAndSharedWindows(t *testing.T) {
	s, _ := fixture(t)
	cfg := s.cfg
	cfg.HigherTiers = []Tier{{Minimum: 150, RPM: 2, Daily: 3}, {Minimum: 300, RPM: 10}}
	used := 150*cfg.QuotaPerUnit - 1
	a, err := s.change(t.Context(), Identity{UID: 41, Used: &used}, "bind", nil)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 14, 15, 58, 20, 0, time.UTC) // 23:58:20 in China
	m := a.membership(cfg, now)
	if m == nil || m.Level != 1 || m.Next.Minimum != 150 || m.DailyRemaining != nil {
		t.Fatalf("wrong starting tier: %+v", m)
	}
	used++
	a, err = s.change(t.Context(), Identity{UID: a.UID, Used: &used}, "bind", nil)
	if err != nil {
		t.Fatal(err)
	}
	m = a.membership(cfg, now)
	if m.Level != 2 || m.RPM != 2 || *m.DailyRemaining != 3 {
		t.Fatalf("wrong threshold: %+v", m)
	}
	var accepted atomic.Int64
	var wg sync.WaitGroup
	for range 12 {
		wg.Go(func() {
			retry, err := s.consume(t.Context(), a, m, now, cfg.rules()[0])
			if err != nil {
				t.Error(err)
			} else if retry == 0 {
				accepted.Add(1)
			} else if retry != 40 {
				t.Errorf("unexpected minute retry: %d", retry)
			}
		})
	}
	wg.Wait()
	if accepted.Load() != 2 {
		t.Fatalf("accepted %d concurrent requests", accepted.Load())
	}
	// A reset, an unlimited personal RPM and a new minute must not replenish
	// the day allowance. Rejected requests must not use the remaining slot.
	zero := 0
	if _, err = s.changeAs(t.Context(), Identity{UID: a.UID}, "limit", &zero, 1); err != nil {
		t.Fatal(err)
	}
	a, err = s.changeAs(t.Context(), Identity{UID: a.UID}, "admin_reset", nil, 1)
	if err != nil {
		t.Fatal(err)
	}
	now = now.Add(time.Minute)
	m = a.membership(cfg, now)
	if m.MinuteUsed != 0 || m.RPM != 0 || m.DailyUsed != 2 || *m.DailyRemaining != 1 {
		t.Fatalf("allowance incorrectly reset: %+v", m)
	}
	for _, want := range []int{0, 40} {
		if retry, err := s.consume(t.Context(), a, m, now, cfg.rules()[0]); err != nil || retry != want {
			t.Fatalf("daily limit: got %d want %d, %v", retry, want, err)
		}
	}
	now = now.Add(40 * time.Second)
	if retry, err := s.consume(t.Context(), a, a.membership(cfg, now), now, cfg.rules()[0]); err != nil || retry != 0 {
		t.Fatalf("midnight: %d %v", retry, err)
	}
	if err := s.db.First(&a, a.UID).Error; err != nil || a.DayCount != 1 || a.MinuteCount != 1 {
		t.Fatalf("midnight counters: %+v, %v", a, err)
	}
}

func TestPathAndAccountLimitsShareOneCharge(t *testing.T) {
	s, _ := fixture(t)
	cfg := s.cfg
	cfg.Minimum, cfg.RPM, cfg.DailyLimit = 0, 2, 3
	s.activate(cfg, SettingsRow{Revision: 1})
	a, err := s.change(t.Context(), Identity{UID: 41}, "bind", nil)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 14, 15, 57, 30, 0, time.UTC)
	v1 := ForwardRule{Path: "/v1", Enabled: true, RPM: 1, Daily: 2}
	v2 := ForwardRule{Path: "/v2", Enabled: true, Daily: 1}
	api := ForwardRule{Path: "/api", Enabled: true}
	call := func(rule ForwardRule, want int) {
		t.Helper()
		if got, err := s.consume(t.Context(), a, a.membership(cfg, now), now, rule); err != nil || got != want {
			t.Fatalf("%s: retry %d, want %d: %v", rule.Path, got, want, err)
		}
	}
	call(v1, 0)
	call(v1, 30) // path RPM, still one slot for another path
	call(v2, 0)
	call(api, 30) // account RPM
	now = now.Add(time.Minute)
	call(v2, 90) // path daily limit survived minute rollover
	call(v1, 0)
	call(api, 90) // account daily limit
	if err := s.db.First(&a, 41).Error; err != nil || a.DayCount != 3 || a.V1Day != 2 || a.V2Day != 1 || a.APIDay != 0 || a.V2Minute != 0 {
		t.Fatalf("rejected calls charged or minute counts carried over: %+v, %v", a, err)
	}
	now = now.Add(90 * time.Second)
	call(v2, 0)
	if err := s.db.First(&a, 41).Error; err != nil || a.DayCount != 1 || a.V1Day != 0 || a.V2Day != 1 {
		t.Fatal("path counters did not reset at midnight", err)
	}
}

func TestSettingsAndGateway(t *testing.T) {
	s, h := fixture(t)
	var admin *http.Cookie
	post := func(path string, data any, want int) *httptest.ResponseRecorder {
		t.Helper()
		body, err := json.Marshal(data)
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest("POST", "/api/admin/"+path, bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-UriExpress", "1")
		if admin != nil {
			req.AddCookie(admin)
		}
		out := httptest.NewRecorder()
		h.ServeHTTP(out, req)
		if out.Code != want {
			t.Fatalf("%s: %d want %d: %s", path, out.Code, want, out.Body)
		}
		return out
	}
	post("settings", map[string]any{"restore": true, "revision": 0}, 401)
	admin = post("login", map[string]string{"username": "admin", "password": "password-test"}, 204).Result().Cookies()[0]
	v := s.cfg.settings()
	v.Branding.Logo = "https://third-party.example/logo.png"
	update := map[string]any{"revision": 0, "values": &v}
	post("settings", update, 400)
	v.Branding.Logo = logoPrefix + "bm90LWFuLWltYWdl"
	post("settings", update, 400)
	v.Branding.Logo = ""
	v.Branding.Color = "red"
	post("settings", update, 400)
	v.Branding.Color = "#047065"
	v.Branding.Name = "Test Express"
	v.Branding.Announcement = strings.Repeat("中", 241)
	post("settings", update, 400)
	v.Branding.Announcement = "测试公告"
	v.Tiers = []Tier{{Minimum: 50, RPM: 5}, {Minimum: 50, RPM: 10, Daily: 2}}
	post("settings", update, 400)
	v.Tiers[1].Minimum = 100
	v.Proxies = []string{"bad-proxy"}
	post("settings", update, 400)
	v.Proxies = []string{"192.0.2.0/24"}
	post("settings", update, 403)
	secure := true
	v.SecureCookies = &secure
	v.AcceleratedURL = "https://unapproved.example.com/v1"
	post("settings", update, 400)
	v.AcceleratedURL = "https://next.example.com:8443/v1"
	post("settings", update, 403)
	update["password"] = "password-test"
	post("settings", update, 200)
	post("settings", update, 409)
	newLogin := post("login", map[string]string{"username": "admin", "password": "password-test"}, 204)
	if !newLogin.Result().Cookies()[0].Secure {
		t.Fatal("cookie security setting not applied to new login")
	}
	admin = newLogin.Result().Cookies()[0]
	public, _ := json.Marshal(s.active.Load().public())
	if strings.Contains(string(public), "next.example.com") || !strings.Contains(string(public), "测试公告") {
		t.Fatal("public settings must include the announcement but not a private upstream")
	}
	used := 50 * s.cfg.QuotaPerUnit
	a, err := s.change(t.Context(), Identity{UID: 41, Used: &used}, "bind", nil)
	if err != nil || a.Route == nil {
		t.Fatalf("new threshold was not applied: %v", err)
	}
	check := func(key string, status int) {
		t.Helper()
		req := httptest.NewRequest("GET", "/internal/auth", nil)
		req.Header.Set("X-Gateway-Secret", s.gateway)
		req.Header.Set("Authorization", "Bearer "+key)
		req.Header.Set("X-Original-URI", "/"+*a.Route+"/v1/models")
		out := httptest.NewRecorder()
		h.ServeHTTP(out, req)
		if out.Code != status || (status == 429 && out.Header().Get("Retry-After") == "") {
			t.Fatalf("unexpected auth result %d, expected %d", out.Code, status)
		}
		if status == 204 && out.Header().Get("X-Relay-Target") != "https://next.example.com:8443" {
			t.Fatal("relay did not use updated origin")
		}
	}
	check("sk-userBBBB", 403)
	check("sk-userAAAA", 204)
	check("sk-limitedA", 204)
	check("sk-userAAAA", 429)
	if err := s.db.First(&a, a.UID).Error; err != nil || *a.Used != 100*s.cfg.QuotaPerUnit {
		t.Fatal("a new consumption snapshot did not upgrade the account")
	}
	restarted, err := New(s.db, s.cache, s.cfg, s.gateway, s.secret, "", "")
	if err != nil || restarted.active.Load().revision != 1 || restarted.active.Load().DailyLimit != 0 ||
		restarted.active.Load().AcceleratedURL != v.AcceleratedURL || restarted.active.Load().Branding != *v.Branding {
		t.Fatalf("settings did not survive a restart: %v", err)
	}
	post("settings", map[string]any{"revision": 1, "restore": true, "password": "password-test"}, 200)
	if got := s.active.Load(); got.custom || got.Minimum != s.cfg.Minimum || got.AcceleratedURL != s.cfg.AcceleratedURL || got.Branding != s.cfg.Branding {
		t.Fatal("file defaults not restored")
	}
}
