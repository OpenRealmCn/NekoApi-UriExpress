package express

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"
)

func apiRequest(t *testing.T, h http.Handler, path, body string, cookie *http.Cookie, want int) *http.Response {
	t.Helper()
	method := http.MethodGet
	if body != "" {
		method = http.MethodPost
	}
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-UriExpress", "1")
	if cookie != nil {
		req.AddCookie(cookie)
	}
	out := httptest.NewRecorder()
	h.ServeHTTP(out, req)
	if out.Code != want {
		t.Fatalf("%s: got %d, want %d", path, out.Code, want)
	}
	return out.Result()
}

func TestPasswordRotationRevokesAllDevices(t *testing.T) {
	s, h := fixture(t)
	const login = `{"username":"admin","password":"password-test"}`
	first := apiRequest(t, h, "/api/admin/login", login, nil, 204).Cookies()[0]
	second := apiRequest(t, h, "/api/admin/login", login, nil, 204).Cookies()[0]
	apiRequest(t, h, "/api/admin/password", `{"current_password":"incorrect","new_password":"new-test-password"}`, first, 403)
	apiRequest(t, h, "/api/admin/overview", "", second, 200)
	apiRequest(t, h, "/api/admin/password", `{"current_password":"password-test","new_password":"new-test-password"}`, first, 204)
	apiRequest(t, h, "/api/admin/overview", "", first, 401)
	apiRequest(t, h, "/api/admin/overview", "", second, 401)
	apiRequest(t, h, "/api/admin/login", login, nil, 401)
	apiRequest(t, h, "/api/admin/login", `{"username":"admin","password":"new-test-password"}`, nil, 204)
	var records []Event
	if err := s.db.Where("action = ?", "password_change").Order("id").Find(&records).Error; err != nil ||
		len(records) != 2 || records[0].Status != 403 || records[1].Status != 204 || records[1].ActorID != 1 {
		t.Fatal("rotation audit missing", err)
	}
}

func TestGatewayOnlyAndQueryCredentials(t *testing.T) {
	s, h := fixture(t)
	s.cfg.GatewayOnly = true
	apiRequest(t, h, "/healthz", "", nil, 204)
	apiRequest(t, h, "/api/config", "", nil, 403)
	req := httptest.NewRequest("GET", "/api/config", nil)
	req.Header.Set("X-UriExpress-Peer", peerToken(s.gateway))
	out := httptest.NewRecorder()
	h.ServeHTTP(out, req)
	if out.Code != 200 || req.Header.Get("X-UriExpress-Peer") != "" {
		t.Fatal("authenticated gateway should pass, without forwarding the peer header")
	}
	if key, _ := credentials(http.Header{}, url.Values{"key": {"sk-testOnly"}}); key != "" {
		t.Fatal("query-only credential accepted")
	}
}

func TestPolicyChangeDuringLookup(t *testing.T) {
	s, _ := fixture(t)
	ctx := t.Context()
	if _, err := s.change(ctx, Identity{UID: 60}, "bind", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := s.change(ctx, Identity{UID: 60}, "grant", nil); !errors.Is(err, errDenied) {
		t.Fatal("policy changes require an administrator")
	}
	a, err := s.changeAs(ctx, Identity{UID: 60}, "grant", nil, 1)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	m := a.membership(s.cfg, now)
	if _, err := s.changeAs(ctx, Identity{UID: 60}, "revoke", nil, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := s.consume(ctx, a, m, now, s.cfg.rules()[0]); !errors.Is(err, errDenied) {
		t.Fatal("stale grant should not be charged or authorized", err)
	}
	if err := s.db.First(&a, a.UID).Error; err != nil || a.DayCount != 0 || a.MinuteCount != 0 {
		t.Fatal("stale policy changed counters", err)
	}
}

func TestRealmIsolation(t *testing.T) {
	s, _ := fixture(t)
	next := s.cfg
	next.AccountRealm = "different-account-store"
	if _, err := New(s.db, s.cache, next, s.gateway, s.secret, "", ""); err == nil || !strings.Contains(err.Error(), "account_realm") {
		t.Fatal("database must not change identity providers in place", err)
	}
	next = s.cfg
	next.NewAPIURL = "https://same-provider-alias.example.org"
	alias, err := New(s.db, s.cache, next, s.gateway, s.secret, "", "")
	if err != nil || alias.namespace != s.namespace {
		t.Fatal("same-provider alias lost namespace", err)
	}
}

func TestDefinitiveKeyRejectionRevokesSession(t *testing.T) {
	s, h := fixture(t)
	const body = `{"key":"sk-userAAAA"}`
	session := apiRequest(t, h, "/api/user/login", body, nil, 204).Cookies()[0]
	denied := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer denied.Close()
	cfg := s.cfg
	cfg.NewAPIURL = denied.URL
	s.activate(cfg, SettingsRow{Revision: 1})
	apiRequest(t, h, "/api/user/login", body, nil, 401)
	apiRequest(t, h, "/api/user/me", "", session, 401)
	s.activate(s.cfg, SettingsRow{Revision: 2})
	apiRequest(t, h, "/api/user/login", body, nil, 204)
	apiRequest(t, h, "/api/user/me", "", session, 401)
}

func TestRejectionWhileLoginIsWaiting(t *testing.T) {
	s, h := fixture(t)
	binding, resume := make(chan struct{}), make(chan struct{})
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-binding:
			w.WriteHeader(http.StatusUnauthorized)
		default:
			upstream(w, r)
		}
	}))
	defer origin.Close()
	cfg := s.cfg
	cfg.NewAPIURL = origin.URL
	s.activate(cfg, SettingsRow{Revision: 1})
	const body = `{"key":"sk-userAAAA"}`
	req := httptest.NewRequest("POST", "/api/user/login", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-UriExpress", "1")
	out := httptest.NewRecorder()
	done := make(chan struct{})
	func() {
		// Hold the first login between the upstream check and account binding.
		defer close(resume)
		if err := s.db.Callback().Create().Before("gorm:create").Register("test:pause_bind", func(tx *gorm.DB) {
			if tx.Statement.Table == "accounts" {
				close(binding)
				<-resume
			}
		}); err != nil {
			t.Fatal(err)
		}
		go func() {
			defer close(done)
			h.ServeHTTP(out, req)
		}()
		select {
		case <-binding:
		case <-time.After(3 * time.Second):
			t.Fatal("live lookup did not finish")
		}
		apiRequest(t, h, "/api/user/login", body, nil, 401)
	}()
	<-done
	if out.Code != 401 || len(out.Result().Cookies()) != 0 {
		t.Fatalf("pending login did not reject revoked credential: %d", out.Code)
	}
}

func TestResourceCeilings(t *testing.T) {
	s, h := fixture(t)
	for len(s.passwords) < cap(s.passwords) {
		s.passwords <- struct{}{}
	}
	apiRequest(t, h, "/api/admin/login", `{"username":"admin","password":"password-test"}`, nil, 429)
	for len(s.lookups) < cap(s.lookups) {
		s.lookups <- struct{}{}
	}
	apiRequest(t, h, "/api/user/login", `{"key":"sk-userAAAA"}`, nil, 429)
	for len(s.streams) < cap(s.streams) {
		s.streams <- struct{}{}
	}
	apiRequest(t, h, "/api/config/stream", "", nil, 429)
	apiRequest(t, h, "/healthz", "", nil, 204)
}
