package express

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestActivationNeedsConsentAndChargesOnce(t *testing.T) {
	var completions atomic.Int32
	var changed, visible atomic.Bool
	const key = "sk-fixtureUnused"
	s, h := fixtureWithOrigin(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/usage/token/":
			fmt.Fprint(w, `{"code":true,"data":{"total_used":0,"user_quota":{"total_used":50000000}}}`)
		case "/v1/models":
			model := "test-mini"
			if changed.Load() {
				model = "new-mini"
			}
			fmt.Fprintf(w, `{"data":[{"id":"test-image"},{"id":"other","supported_endpoint_types":["embedding"]},{"id":"test-large"},{"id":"%s","supported_endpoint_types":["openai"]}]}`, model)
		case "/api/log/token":
			if visible.Load() {
				fmt.Fprint(w, `{"success":true,"data":[{"user_id":41}]}`)
			} else {
				fmt.Fprint(w, `{"success":true,"data":[]}`)
			}
		case "/v1/chat/completions":
			completions.Add(1)
			var body struct {
				Model    string
				Messages []struct{ Role, Content string }
				Max      int `json:"max_tokens"`
				N        int
				Stream   bool
			}
			if r.Method != "POST" || r.Header.Get("Authorization") != "Bearer "+key ||
				json.NewDecoder(r.Body).Decode(&body) != nil || body.Model != "test-mini" || body.Max != 1 ||
				body.N != 1 || body.Stream || len(body.Messages) != 1 || body.Messages[0].Role != "user" || body.Messages[0].Content != "hi" {
				t.Error("activation did not match the authorized one-token request")
			}
			fmt.Fprint(w, `{"choices":[]}`)
		default:
			t.Errorf("unexpected call: %s", r.URL.Path)
		}
	}))
	const login = `{"key":"` + key + `"}`
	offer := func() string {
		t.Helper()
		resp := apiRequest(t, h, "/api/user/login", login, nil, 403)
		defer resp.Body.Close()
		var data struct {
			Activation struct{ Challenge, Model string }
		}
		if err := json.NewDecoder(resp.Body).Decode(&data); err != nil || data.Activation.Model != "test-mini" || len(data.Activation.Challenge) != 32 {
			t.Fatal("missing valid activation offer", err)
		}
		return fmt.Sprintf(`{"key":%q,"challenge":%q,"consent":true}`, key, data.Activation.Challenge)
	}
	const activate = "/api/user/activate"
	confirm, second := offer(), offer()
	apiRequest(t, h, activate, strings.Replace(confirm, "true", "false", 1), nil, 400)
	apiRequest(t, h, activate, strings.Replace(confirm, key, "sk-otherUnused", 1), nil, 409)
	changed.Store(true)
	apiRequest(t, h, activate, confirm, nil, 409)
	changed.Store(false)
	if completions.Load() != 0 {
		t.Fatal("sent a completion before valid confirmation")
	}
	// Two legitimately issued tickets may be submitted from different tabs.
	// The origin has billed the request but the usage log is still delayed.
	var wg sync.WaitGroup
	for _, body := range []string{confirm, second} {
		wg.Go(func() {
			req := httptest.NewRequest("POST", activate, strings.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("X-UriExpress", "1")
			out := httptest.NewRecorder()
			h.ServeHTTP(out, req)
			if out.Code != 409 || len(out.Result().Cookies()) > 0 {
				t.Errorf("unverified account got %d", out.Code)
			}
		})
	}
	wg.Wait()
	apiRequest(t, h, activate, confirm, nil, 409)
	apiRequest(t, h, "/api/user/login", login, nil, 409)
	visible.Store(true)
	apiRequest(t, h, "/api/user/login", login, nil, 204)
	if completions.Load() != 1 {
		t.Fatalf("billed %d times", completions.Load())
	}
	if ttl := s.cache.TTL(t.Context(), s.digest("hi:"+key)).Val(); ttl < 23*time.Hour || ttl > 24*time.Hour {
		t.Fatalf("unexpected activation guard duration: %s", ttl)
	}
	keys, err := s.cache.Keys(t.Context(), "*").Result()
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range keys {
		if strings.Contains(k, key) || strings.Contains(s.cache.Get(t.Context(), k).Val(), key) {
			t.Fatal("plaintext credential retained in Redis")
		}
	}
}

func TestActivationUnavailableWithoutClearEvidence(t *testing.T) {
	for _, tc := range []struct{ name, usage, models, logs string }{
		{"missing usage", `{}`, `[{"id":"test-mini"}]`, `[]`},
		{"nonzero usage", `{"total_used":10}`, `[{"id":"test-mini"}]`, `[]`},
		{"no models", `{"total_used":0}`, `[]`, `[]`},
		{"no chat models", `{"total_used":0}`, `[{"id":"embedding"},{"id":"other","supported_endpoint_types":["audio"]}]`, `[]`},
		{"ambiguous account", `{"total_used":0}`, `[{"id":"test-mini"}]`, `[{"user_id":1},{"user_id":2}]`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api/usage/token/":
					fmt.Fprintf(w, `{"success":true,"data":%s}`, tc.usage)
				case "/v1/models":
					fmt.Fprintf(w, `{"data":%s}`, tc.models)
				case "/api/log/token":
					fmt.Fprintf(w, `{"success":true,"data":%s}`, tc.logs)
				default:
					t.Errorf("unexpected request %s", r.URL.Path)
				}
			}))
			defer server.Close()
			id, err := newAPI(Config{NewAPIURL: server.URL, Timeout: time.Second}).Lookup(t.Context(), "sk-testAccount")
			if err != errUnverified || id.activationModel != "" {
				t.Fatal("unexpected activation eligibility", err)
			}
		})
	}
}
