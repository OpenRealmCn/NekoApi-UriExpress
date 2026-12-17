package express

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/alicebob/miniredis/v2"
	"github.com/glebarez/sqlite"
	"github.com/redis/go-redis/v9"
	"gorm.io/gorm"
)

func upstream(w http.ResponseWriter, r *http.Request) {
	key := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	uid := 41
	if key == "sk-userBBBB" {
		uid = 42
	}
	w.Header().Set("Content-Type", "application/json")
	switch r.URL.Path {
	case "/api/usage/token/":
		quota := `,"user_quota":{"total_used":50000000,"total_available":126250000}`
		if key == "sk-limitedA" {
			quota = `,"unlimited_quota":true`
		}
		if key == "sk-userBBBB" {
			quota = `,"user_quota":{"total_used":49999999,"total_available":0}`
		}
		fmt.Fprintf(w, `{"code":true,"data":{"total_used":999999999,"total_available":18750000%s}}`, quota)
	case "/api/log/token":
		if key == "sk-nologAAA" {
			fmt.Fprint(w, `{"success":true,"data":[]}`)
			return
		}
		fmt.Fprintf(w, `{"success":true,"data":[{"user_id":%d}]}`, uid)
	case "/v1/models":
		if key == "sk-disabled" {
			w.WriteHeader(401)
			return
		}
		fmt.Fprint(w, `{"data":[]}`)
	default:
		w.WriteHeader(404)
	}
}

func testStorage(t *testing.T) (*gorm.DB, *redis.Client) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	conn, _ := db.DB()
	conn.SetMaxOpenConns(1)
	cache := redis.NewClient(&redis.Options{Addr: miniredis.RunT(t).Addr()})
	t.Cleanup(func() { cache.Close(); conn.Close() })
	return db, cache
}

func fixture(t *testing.T) (*Service, http.Handler) {
	t.Helper()
	return fixtureWithOrigin(t, http.HandlerFunc(upstream))
}

func fixtureWithOrigin(t *testing.T, origin http.Handler) (*Service, http.Handler) {
	t.Helper()
	fake := httptest.NewServer(origin)
	t.Cleanup(fake.Close)
	cfg, err := LoadConfig("../../config.example.yaml")
	if err != nil {
		t.Fatal(err)
	}
	cfg.NewAPIURL = fake.URL
	cfg.AcceleratedURL = fake.URL + "/v1"
	cfg.LocalHTTP = true
	cfg.Upstreams = []UpstreamPair{{fake.URL, "https://next.example.com:8443/v1"}}
	cfg.SecureCookies = false
	db, cache := testStorage(t)
	s, err := New(db, cache, cfg, strings.Repeat("g", 32), strings.Repeat("s", 32), "admin", "password-test")
	if err != nil {
		t.Fatal(err)
	}
	h, err := s.Handler(nil)
	if err != nil {
		t.Fatal(err)
	}
	return s, h
}

func TestKeyFlow(t *testing.T) {
	s, h := fixture(t)
	call := func(path, body string, cookie *http.Cookie, status int) *httptest.ResponseRecorder {
		t.Helper()
		method := "GET"
		if body != "" {
			method = "POST"
		}
		req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
		if cookie != nil {
			req.AddCookie(cookie)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-UriExpress", "1")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != status {
			t.Fatalf("%s got %d want %d: %s", path, w.Code, status, w.Body)
		}
		return w
	}
	login := func(key string) *http.Cookie {
		t.Helper()
		return call("/api/user/login", `{"key":"`+key+`"}`, nil, 204).Result().Cookies()[0]
	}
	me := func(cookie *http.Cookie) Profile {
		t.Helper()
		w := call("/api/user/me", "", cookie, 200)
		var out struct {
			Profile Profile `json:"profile"`
		}
		if e := json.Unmarshal(w.Body.Bytes(), &out); e != nil {
			t.Fatal(e)
		}
		return out.Profile
	}
	call("/api/user/login", `{"key":"sk-nologAAA"}`, nil, 403)
	call("/api/user/login", `{"key":"sk-disabled"}`, nil, 401)
	a := login("sk-userAAAA")
	base := me(a).Base
	if !strings.HasSuffix(base, "/") {
		t.Fatal("missing route at threshold")
	}
	limited := login("sk-limitedA")
	if other := me(limited); other.Base != base || other.Used != nil || other.Membership != nil {
		t.Fatal("unexpected route or quota disclosure")
	}
	if b := me(limited).Balance; b == nil || !b.Unlimited || b.Account != nil {
		t.Fatal("limited key disclosed account balance or lost its unlimited flag")
	}
	if b := me(a).Balance; b == nil || b.Unlimited || b.Token == nil || *b.Token != 18750000 ||
		b.Account == nil || *b.Account != 126250000 || b.CheckedAt.IsZero() {
		t.Fatal("another login changed the original key's balance")
	}
	call("/api/user/reset", "{}", limited, 403)
	other := me(login("sk-userBBBB"))
	if other.Eligible {
		t.Fatal("token usage mistaken for account usage")
	}
	if other.Balance == nil || other.Balance.Account == nil || *other.Balance.Account != 0 {
		t.Fatal("zero balance should not be treated as missing permission")
	}
	models := httptest.NewRequest("GET", "/internal/auth", nil)
	models.Header.Set("X-Gateway-Secret", s.gateway)
	models.Header.Set("X-Original-URI", strings.TrimPrefix(base, s.cfg.PublicURL)+"v1/models")
	models.Header.Set("Authorization", "Bearer sk-userAAAA")
	result := httptest.NewRecorder()
	h.ServeHTTP(result, models)
	if result.Code != 204 || result.Header().Get("X-Relay-URI") != "/v1/models" || result.Header().Get("X-Relay-Authorization") != "Bearer sk-userAAAA" {
		t.Fatalf("model list not authorized for the issued Base URL: %d", result.Code)
	}
	check := func(path string, key string, status int) {
		t.Helper()
		r := httptest.NewRequest("GET", "/internal/auth", nil)
		r.Header.Set("X-Gateway-Secret", s.gateway)
		r.Header.Set("X-Original-URI", strings.TrimPrefix(path, s.cfg.PublicURL)+"v1/realtime?model=audio")
		r.Header.Set("Sec-WebSocket-Protocol", "realtime, openai-insecure-api-key."+key)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("gateway %d, want %d", w.Code, status)
		}
		if status == 204 && (w.Header().Get("X-Relay-Authorization") != "Bearer "+key || w.Header().Get("X-Relay-URI") != "/v1/realtime?model=audio" || w.Header().Get("X-Relay-Protocols") != "realtime") {
			t.Fatal("unsafe WS relay headers")
		}
	}
	check(base, "sk-limitedA", 204)
	check(base, "sk-userBBBB", 403)
	call("/api/user/reset", "{}", a, 200)
	call("/api/user/reset", "{}", a, 409)
	check(base, "sk-userAAAA", 404)
	if current := me(a); current.Base == base || current.NextReset == nil {
		t.Fatal("reset did not rotate the address or set cooldown")
	}
	base = me(a).Base
	call("/api/admin/overview", "", a, 401)
	admin := call("/api/admin/login", `{"username":"admin","password":"password-test"}`, nil, 204).Result().Cookies()[0]
	call("/api/admin/accounts/41", `{"action":"admin_reset"}`, admin, 200)
	check(base, "sk-limitedA", 404)
	call("/api/user/me", "", a, 401)
	call("/api/user/me", "", limited, 401)
	a = login("sk-userAAAA")
	newBase := me(a).Base
	check(newBase, "sk-userAAAA", 204)
	call("/api/admin/accounts/41", `{"action":"block"}`, admin, 200)
	check(newBase, "sk-limitedA", 403)
	call("/api/user/me", "", a, 403)
	call("/api/admin/accounts/41", `{"action":"unblock"}`, admin, 200)
	call("/api/user/me", "", a, 401)
	check(newBase, "sk-userAAAA", 204)
	call("/api/admin/accounts/42", `{"action":"grant"}`, admin, 200)
	b := me(login("sk-userBBBB"))
	if !b.Eligible {
		t.Fatal("grant not applied")
	}
	call("/api/admin/accounts/42", `{"action":"limit","rpm":1}`, admin, 200)
	check(b.Base, "sk-userBBBB", 204)
	check(b.Base, "sk-userBBBB", 429)
}

func TestBaseURLInfo(t *testing.T) {
	_, h := fixture(t)
	base := "/" + strings.Repeat("a", 32) + "/v1"
	for _, tc := range []struct {
		path, accept string
		want         int
	}{
		{base + "?key=private", "text/html", 302},
		{base + "/", "text/html", 302},
		{base, "*/*", 200},
		{base + "/", "application/json", 200},
		{"/myapp/", "text/html", 302},
		{"/myapp", "application/json", 200},
		{"/myapp/v2", "application/json", 404},
		{"/admin/v1", "text/html", 404},
		{base + "/models", "text/html", 404}, // Only the gateway handles real API calls.
	} {
		req := httptest.NewRequest("GET", tc.path, nil)
		req.Header.Set("Accept", tc.accept)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != tc.want || w.Header().Get("X-Relay-URI") != "" {
			t.Errorf("%s: got %d, want %d", tc.path, w.Code, tc.want)
		}
		if tc.want == 302 && (w.Header().Get("Location") != "/docs" || w.Header().Get("Referrer-Policy") != "no-referrer") {
			t.Error("guide redirect must not forward the private URL")
		}
		if tc.want == 200 && (!json.Valid(w.Body.Bytes()) || !strings.Contains(w.Body.String(), "/models")) {
			t.Error("missing connection instructions")
		}
	}
}

func TestExampleRelayDoesNotConsumeAllowance(t *testing.T) {
	s, h := fixture(t)
	used := s.cfg.threshold()
	a, err := s.change(t.Context(), Identity{UID: 41, Used: &used}, "bind", nil)
	if err != nil || a.Route == nil {
		t.Fatalf("issue route: %v", err)
	}
	cfg := s.cfg
	cfg.AcceleratedURL = "https://upstream.example.com/v1"
	s.activate(cfg, SettingsRow{})
	request := func() *httptest.ResponseRecorder {
		req := httptest.NewRequest("GET", "/internal/auth", nil)
		req.Header.Set("X-Gateway-Secret", s.gateway)
		req.Header.Set("X-Original-URI", "/"+*a.Route+"/v1/models")
		req.Header.Set("Authorization", "Bearer sk-userAAAA")
		out := httptest.NewRecorder()
		h.ServeHTTP(out, req)
		return out
	}
	if out := request(); out.Code != 503 || out.Header().Get("X-Relay-Authorization") != "" {
		t.Fatal("example relay must not receive a user credential")
	}
	cfg.AcceleratedURL = "https://relay.example.net/v1"
	s.activate(cfg, SettingsRow{Revision: 1})
	if out := request(); out.Code != 204 || out.Header().Get("X-Relay-Target") != "https://relay.example.net" {
		t.Fatal("a live configuration change should enable forwarding immediately")
	}
	if err := s.db.First(&a, a.UID).Error; err != nil || a.DayCount != 1 || a.MinuteCount != 1 {
		t.Fatalf("only the configured request should count: %v", err)
	}
}

func TestGatewayRejectsAmbiguousCredentials(t *testing.T) {
	s, h := fixture(t)
	for _, tc := range []struct {
		path, header, value string
		want                int
	}{
		{"/v1/models?key=sk-userBBBB", "", "", 401},
		{"/v1/models?%6Bey=sk-userBBBB", "", "", 401},
		{"/v1/models?API_KEY=sk-userBBBB", "", "", 401},
		{"/v1/messages", "X-Api-Key", "sk-userBBBB", 401},
		{"/v1/realtime", "Sec-WebSocket-Protocol", "realtime, openai-insecure-api-key.sk-userBBBB", 401},
		{"/v1/chat/completions", "Authorization", "Bearer sk-userBBBB", 401},
		{"/v1/../api/user/self", "", "", 404},
		{"/v1/models", "X-Gateway-Secret", "bad", 403},
	} {
		r := httptest.NewRequest("GET", "/internal/auth", nil)
		r.Header.Set("X-Gateway-Secret", s.gateway)
		r.Header.Set("X-Original-URI", "/"+strings.Repeat("a", 32)+tc.path)
		r.Header.Set("Authorization", "Bearer sk-userAAAA")
		if tc.header == "X-Gateway-Secret" {
			r.Header.Set(tc.header, tc.value)
		} else if tc.header != "" {
			r.Header.Add(tc.header, tc.value)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != tc.want || w.Header().Get("X-Relay-Authorization") != "" {
			t.Errorf("unexpected result for %s %s: %d", tc.path, tc.header, w.Code)
		}
	}
}

func TestConcurrentIssue(t *testing.T) {
	s, _ := fixture(t)
	used := s.cfg.threshold()
	var wg sync.WaitGroup
	paths := make(chan string, 12)
	for range 12 {
		wg.Go(func() {
			a, err := s.change(t.Context(), Identity{UID: 101, Used: &used}, "bind", nil)
			if err != nil || a.Route == nil {
				t.Errorf("issue: %v", err)
				return
			}
			paths <- *a.Route
		})
	}
	wg.Wait()
	close(paths)
	want := <-paths
	for path := range paths {
		if path != want {
			t.Fatal("multiple routes created")
		}
	}
}

// Opt in with BROWSER_TEST=1 after building web/dist. All services are private
// to this test; no live API credentials or running database are required.
func TestBrowser(t *testing.T) {
	if os.Getenv("BROWSER_TEST") != "1" {
		t.Skip("opt-in browser test")
	}
	var activated atomic.Bool
	s, _ := fixtureWithOrigin(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "Bearer sk-unusedKey" && !activated.Load() {
			switch r.URL.Path {
			case "/api/usage/token/":
				fmt.Fprint(w, `{"code":true,"data":{"total_used":0}}`)
			case "/api/log/token":
				fmt.Fprint(w, `{"success":true,"data":[]}`)
			case "/v1/models":
				fmt.Fprint(w, `{"data":[{"id":"fixture-mini","supported_endpoint_types":["openai"]}]}`)
			case "/v1/chat/completions":
				activated.Store(true)
				fmt.Fprint(w, `{"choices":[]}`)
			}
			return
		}
		upstream(w, r)
	}))
	h, err := s.Handler(os.DirFS("../../web/dist"))
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(h)
	defer server.Close()
	cmd := exec.CommandContext(t.Context(), "python", "../../web/tests/browser.py", server.URL)
	out, err := cmd.CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatal(err)
	}
}
