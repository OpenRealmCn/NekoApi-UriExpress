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
