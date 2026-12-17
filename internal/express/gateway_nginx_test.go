package express

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// Optional local integration check for hosts without a Docker daemon. All
// listeners are loopback-only, and the credential and services are fixtures.
func TestNginxRelay(t *testing.T) {
	bin := os.Getenv("TEST_NGINX")
	if bin == "" {
		t.Skip("set TEST_NGINX to a local nginx binary to test the rendered gateway")
	}
	s, h := fixture(t)
	s.cfg.GatewayOnly = true
	app := httptest.NewServer(h)
	defer app.Close()
	var publicHits atomic.Int32
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/status" && r.Header.Get("Authorization") == "" {
			for _, header := range []string{"Cookie", "X-Api-Key", "New-Api-User", "X-UriExpress-Peer", "X-Gateway-Secret"} {
				if r.Header.Get(header) != "" {
					t.Errorf("public request included %s", header)
				}
			}
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprintf(w, `{"success":true,"visit":%d}`, publicHits.Add(1))
			return
		}
		if r.Header.Get("Authorization") != "Bearer sk-userAAAA" || r.Header.Get("Cookie") != "" ||
			r.Header.Get("X-UriExpress-Peer") != "" || r.Header.Get("X-Gateway-Secret") != "" {
			w.WriteHeader(403)
			return
		}
		switch r.URL.Path {
		case "/v2/models", "/api/usage/token/test", "/api", "/api/", "/v1/dashboard/billing/subscription", "/v1/dashboard/billing/usage":
			fmt.Fprint(w, r.URL.RequestURI())
		case "/api/status":
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"success":true}`)
		case "/api/user/self":
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(401)
			fmt.Fprint(w, `{"message":"upstream permission required"}`)
		case "/v1/chat/completions":
			if n, err := io.Copy(io.Discard, r.Body); err != nil || n != 8192 {
				w.WriteHeader(400)
				return
			}
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, "data: fixture\n\n")
		case "/v1/files/fixture":
			w.Header().Set("Content-Type", "text/html")
			w.Header().Set("Content-Disposition", "inline")
			w.Header().Set("Set-Cookie", "test=fixture")
			w.Header().Set("X-Accel-Redirect", "/healthz")
			fmt.Fprint(w, "<p>fixture</p>")
		default:
			upstream(w, r)
		}
	}))
	defer origin.Close()
	s.cfg.NewAPIURL, s.cfg.AcceleratedURL = origin.URL, origin.URL+"/v1"
	s.activate(s.cfg, SettingsRow{Revision: 1})
	var rendered bytes.Buffer
	if err := RenderGateway(&rendered, s.cfg, s.gateway); err != nil {
		t.Fatal(err)
	}
	addr, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	listen := addr.Addr().String()
	addr.Close()
	dir := t.TempDir()
	for _, sub := range []string{"logs", "temp"} {
		if err := os.Mkdir(filepath.Join(dir, sub), 0700); err != nil {
			t.Fatal(err)
		}
	}
	text := strings.NewReplacer(
		"listen 8081;", "listen "+listen+";",
		"app:8080 resolve;", app.Listener.Addr().String()+";",
		"/dev/null", "logs/discard.log",
	).Replace(rendered.String())
	if ca := os.Getenv("TEST_NGINX_CA"); ca != "" {
		text = strings.ReplaceAll(text, "/etc/ssl/certs/ca-certificates.crt", `"`+filepath.ToSlash(ca)+`"`)
	}
	text = `daemon off;
master_process off;
pid logs/nginx.pid;
error_log logs/error.log;
events {}
http {
    client_body_temp_path temp/body;
    proxy_temp_path temp/proxy;
    fastcgi_temp_path temp/fastcgi;
    uwsgi_temp_path temp/uwsgi;
    scgi_temp_path temp/scgi;
` + text + "\n}\n"
	if err := os.WriteFile(filepath.Join(dir, "test.conf"), []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), bin, "-p", filepath.ToSlash(dir)+"/", "-c", "test.conf")
	cmd.Dir = dir
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		cmd.Process.Kill()
		cmd.Wait()
	}()
	root := "http://" + listen
	client := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{}}
	defer client.CloseIdleConnections()
	deadline := time.Now().Add(5 * time.Second)
	for {
		resp, err := client.Get(root + "/healthz")
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode != 204 {
				t.Fatalf("gateway health: %d", resp.StatusCode)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal(err)
		}
		time.Sleep(25 * time.Millisecond)
	}
	request := func(path string, data string, headers http.Header, want int) (http.Header, string) {
		t.Helper()
		method := "GET"
		if data != "" {
			method = "POST"
		}
		req, err := http.NewRequest(method, root+path, strings.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		req.Header = headers.Clone()
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		if err != nil || resp.StatusCode != want {
			t.Fatalf("%s: got %d, want %d, read error: %v", path, resp.StatusCode, want, err)
		}
		return resp.Header, string(body)
	}
	login, _ := request("/api/user/login", `{"key":"sk-userAAAA"}`,
		http.Header{"Content-Type": {"application/json"}, "X-Uriexpress": {"1"}}, 204)
	cookie, _, _ := strings.Cut(login.Get("Set-Cookie"), ";")
	_, me := request("/api/user/me", "", http.Header{"Cookie": {cookie}}, 200)
	var v struct{ Profile Profile }
	if err := json.Unmarshal([]byte(me), &v); err != nil || v.Profile.Base == "" {
		t.Fatal("missing authorized route", err)
	}
	prefix := strings.TrimPrefix(v.Profile.Base, s.cfg.PublicURL)
	if !strings.HasSuffix(prefix, "/") {
		t.Fatal("a shared link should end at the prefix")
	}
	base := prefix + "v1"
	auth := http.Header{"Authorization": {"Bearer sk-userAAAA"}, "Cookie": {"fixture=private"}}
	const marker = "fixture-query-credential"
	request(base+"/models?key="+marker, "", auth, 400)
	request(base+"/models", "", http.Header{"Sec-Fetch-Dest": {"document"}, "Authorization": {"Bearer sk-userAAAA"}}, 403)
	request(base+"/models", "", auth, 200)
	request(prefix+"models", "", auth, 200)
	rootPath := strings.TrimSuffix(prefix, "/")
	request(rootPath+"/api/usage/token/test", "", auth, 404)
	multi := s.cfg
	multi.LinkLimit, multi.CustomLimit = 2, 1
	multi.Forwarding = []ForwardRule{{Path: "/v1", Enabled: true}, {Path: "/v2", Enabled: true}, {Path: "/api", Enabled: true, Daily: 1}}
	s.activate(multi, SettingsRow{Revision: 2})
	request("/api/user/links", `{"prefix":"myapp"}`, http.Header{"Cookie": {cookie}, "Content-Type": {"application/json"}, "X-Uriexpress": {"1"}}, 200)
	request("/myapp/models", "", auth, 200)
	request("/myapp/v1/models", "", auth, 200)
	request("/myapp//v1/models", "", auth, 200)
	request("/myapp/v1//models", "", auth, 404)
	request("/myapp/status", "", auth, 404)
	for _, path := range []string{"/myapp/api", rootPath + "/api/status"} {
		headers, body := request(path, "", nil, 401)
		mediaType, _, _ := mime.ParseMediaType(headers.Get("Content-Type"))
		if mediaType != "application/json" || headers.Get("WWW-Authenticate") != `Bearer realm="UriExpress"` ||
			!json.Valid([]byte(body)) || !strings.Contains(body, "Authorization: Bearer") {
			t.Fatalf("missing relay key instructions: %s %s", headers, body)
		}
	}
	for _, path := range []string{"/v2/models", "/api/usage/token/test?limit=3"} {
		_, body := request("/myapp"+path, "", auth, 200)
		if body != path {
			t.Fatalf("forwarded %q as %q", path, body)
		}
	}
	limitedAPI, _ := request(rootPath+"/api/usage/token/test", "", auth, 429)
	if limitedAPI.Get("Retry-After") == "" {
		t.Fatal("missing shared path retry interval")
	}
	// The regular /api quota has been spent. Balance queries still require a
	// valid owner key, and share the IP budget with keyless public reads.
	multi.PublicEndpoints = PublicEndpoints{Enabled: true, Paths: []string{"/api/status"}, RPM: 6, CacheSeconds: 30, BalanceExempt: true}
	s.activate(multi, SettingsRow{Revision: 20})
	request("/myapp/api/usage/token/", "", nil, 401)
	request("/myapp/api/notice", "", nil, 401)
	request("/myapp/api/status/test", "", nil, 401)
	request("/myapp/api/status", "{}", nil, 401)
	request("/myapp/api/status", "", http.Header{"Authorization": {"Bearer bad"}}, 401)
	request("/myapp/api/status", "", auth, 429)
	request("/myapp/api/usage/token/", "{}", auth, 429)
	readHeaders := http.Header{"Cookie": {"fixture=private"}, "New-Api-User": {"41"}}
	firstRead, cached := request("/myapp/api/status", "", readHeaders, 200)
	if firstRead.Get("Cache-Control") != "no-store" || !strings.Contains(cached, `"visit":1`) {
		t.Fatalf("unexpected public response: %s", cached)
	}
	if _, body := request(prefix+"api/status", "", nil, 200); body != cached || publicHits.Load() != 1 {
		t.Fatal("public cache not shared across active links")
	}
	for _, path := range []string{"/api/usage/token", "/api/usage/token/", "/dashboard/billing/subscription", "/v1/dashboard/billing/usage"} {
		_, body := request("/myapp"+path, "", auth, 200)
		if strings.Contains(path, "token") && !strings.Contains(body, `"user_quota"`) {
			t.Fatal("missing authenticated balance")
		}
	}
	limitedRead, _ := request("/myapp/api/status", "", http.Header{"X-Real-IP": {"203.0.113.12"}}, 429)
	if limitedRead.Get("Retry-After") == "" || publicHits.Load() != 1 {
		t.Fatal("missing IP limit on a public cache hit")
	}
	multi.PublicEndpoints = s.cfg.PublicEndpoints
	s.activate(multi, SettingsRow{Revision: 21})
	request("/myapp/api/status", "", nil, 401)
	stream, body := request(base+"/chat/completions", strings.Repeat(" ", 8192), auth, 200)
	if stream.Get("Content-Type") != "text/event-stream" || body != "data: fixture\n\n" || stream.Get("Content-Disposition") != "" {
		t.Fatal("stream was altered or forced to download")
	}
	file, body := request(base+"/files/fixture", "", auth, 200)
	if file.Get("Content-Disposition") != "attachment" || file.Get("Set-Cookie") != "" ||
		file.Get("X-Content-Type-Options") != "nosniff" || !strings.Contains(file.Get("Content-Security-Policy"), "sandbox") ||
		body != "<p>fixture</p>" {
		t.Fatal("unsafe download response")
	}
	multi.Forwarding = []ForwardRule{{Path: "/v2", Enabled: true}}
	s.activate(multi, SettingsRow{Revision: 3})
	if _, body = request("/myapp/models", "", auth, 200); body != "/v2/models" {
		t.Fatalf("unversioned request did not follow enabled version: %q", body)
	}
	request("/myapp/v1/models", "", auth, 404)
	multi.Forwarding = []ForwardRule{{Path: "/api", Enabled: true}}
	s.activate(multi, SettingsRow{Revision: 4})
	request("/myapp/models", "", auth, 404)
	request("/myapp/api/usage/token/test", "", auth, 200)
	if _, body = request(rootPath+"/api/status", "", auth, 200); body != `{"success":true}` {
		t.Fatalf("unexpected status response: %s", body)
	}
	if _, body = request("/myapp/api/user/self", "", auth, 401); body != `{"message":"upstream permission required"}` {
		t.Fatalf("upstream authorization failure was replaced: %s", body)
	}
	for _, path := range []string{"/api", "/api/"} {
		if _, body = request("/myapp"+path, "", auth, 200); body != path {
			t.Fatalf("API root not preserved: %q", body)
		}
	}
	// Force a real auth_request 429 without depending on a quota window.
	limitedCfg := s.cfg
	limitedCfg.IdentityTTL = 0
	s.activate(limitedCfg, SettingsRow{Revision: 5})
	for len(s.lookups) < cap(s.lookups) {
		s.lookups <- struct{}{}
	}
	limited, _ := request(base+"/models", "", auth, 429)
	if limited.Get("Retry-After") == "" {
		t.Fatal("missing relay retry interval")
	}
	logs, err := os.ReadFile(filepath.Join(dir, "logs", "error.log"))
	if err != nil || bytes.Contains(logs, []byte(marker)) || bytes.Contains(logs, []byte(base)) {
		t.Fatal("gateway error log check failed", err)
	}
}
