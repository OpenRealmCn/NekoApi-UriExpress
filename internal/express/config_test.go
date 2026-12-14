package express

import (
	"bytes"
	"strings"
	"testing"
	"time"
)

func TestExampleConfig(t *testing.T) {
	c, err := LoadConfig("../../config.example.yaml")
	if err != nil || c.threshold() != 50000000 || c.ResetCooldown != 24*time.Hour {
		t.Fatalf("%+v %v", c, err)
	}
	var out bytes.Buffer
	if err := RenderGateway(&out, c, strings.Repeat("k", 32)); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), "upstream.example.com") || strings.Contains(out.String(), "upstream uri_relay") ||
		!strings.Contains(out.String(), "server app:8080 resolve;") {
		t.Fatal("the sample configuration must resolve only the application, not the placeholder")
	}
}

func TestGatewayTarget(t *testing.T) {
	c, err := LoadConfig("../../config.example.yaml")
	if err != nil {
		t.Fatal(err)
	}
	key := strings.Repeat("k", 32)
	var out bytes.Buffer
	c.AcceleratedURL = "https://line.example.net:9443/v1"
	if err := RenderGateway(&out, c, key); err != nil {
		t.Fatal(err)
	}
	for _, expected := range []string{"server line.example.net:9443 resolve;", "proxy_ssl_name $relay_name;", "proxy_pass $relay_target$relay_path;"} {
		if !strings.Contains(out.String(), expected) {
			t.Errorf("missing gateway directive: %s", expected)
		}
	}
	c.AcceleratedURL = c.PublicURL + "/v1"
	if RenderGateway(&out, c, key) == nil {
		t.Fatal("gateway loop accepted")
	}
}

func TestContainerOrigin(t *testing.T) {
	c, err := LoadConfig("../../config.example.yaml")
	if err != nil {
		t.Fatal(err)
	}
	const origin = "http://1panel_new-api:3000"
	c.NewAPIURL, c.AcceleratedURL = origin, origin+"/v1"
	if c.validate() == nil {
		t.Fatal("HTTP container should require explicit approval in config.yaml")
	}
	c.InternalOrigin = origin
	if err := c.validate(); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := RenderGateway(&out, c, strings.Repeat("x", 32)); err != nil || !strings.Contains(out.String(), "server 1panel_new-api:3000 resolve;") {
		t.Fatalf("private service was not rendered: %v", err)
	}
	for _, endpoint := range []string{"http://example.org:3000", "http://1.2.3.4:80", "http://new-api:0", "http://new-api:65536", origin + "/v1", "http://name@new-api:3000", "http://new-api:3000?x=y"} {
		bad := c
		bad.InternalOrigin, bad.NewAPIURL, bad.AcceleratedURL = endpoint, endpoint, endpoint+"/v1"
		if bad.validate() == nil {
			t.Errorf("accepted invalid container address %q", endpoint)
		}
	}
	for _, alter := range []func(*Config){
		func(c *Config) { c.PublicURL = origin },
		func(c *Config) { c.NewAPIURL = "http://other:3000" },
		func(c *Config) { c.AcceleratedURL = "http://1panel_new-api:3001/v1" },
	} {
		bad := c
		alter(&bad)
		if bad.validate() == nil {
			t.Fatal("container exception applied outside the specific private origin")
		}
	}
}

func TestRelayOnlyContainerOrigin(t *testing.T) {
	c, err := LoadConfig("../../config.example.yaml")
	if err != nil {
		t.Fatal(err)
	}
	// The account lookup stays on HTTPS when only forwarding is switched.
	draft := c.settings()
	draft.AcceleratedURL = "http://nekoapi:3000/v1"
	if _, err = draft.apply(c); err == nil || !strings.Contains(err.Error(), "加速上游") || !strings.Contains(err.Error(), "internal_http_origin") {
		t.Fatalf("missing deployment setting should identify the field and fix: %v", err)
	}
	c.InternalOrigin = "http://new-api:3000"
	if _, err = draft.apply(c); err == nil || !strings.Contains(err.Error(), c.InternalOrigin) {
		t.Fatalf("mismatched service name should identify the permitted origin: %v", err)
	}
	c.InternalOrigin = "http://nekoapi:3000"
	next, err := draft.apply(c)
	if err != nil || next.NewAPIURL != c.NewAPIURL || next.AcceleratedURL != draft.AcceleratedURL {
		t.Fatalf("relay-only connection should keep the HTTPS account endpoint: %v", err)
	}
	draft.PublicURL = c.InternalOrigin
	if _, err = draft.apply(c); err == nil || !strings.Contains(err.Error(), "对外地址") {
		t.Fatalf("internal origin cannot serve as the public URL: %v", err)
	}
}
