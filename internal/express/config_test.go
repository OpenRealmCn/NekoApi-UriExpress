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
	for _, expected := range []string{"server line.example.net:9443 resolve;", "proxy_ssl_name line.example.net;", "proxy_pass https://uri_relay$relay_path;"} {
		if !strings.Contains(out.String(), expected) {
			t.Errorf("missing gateway directive: %s", expected)
		}
	}
	c.AcceleratedURL = c.PublicURL + "/v1"
	if RenderGateway(&out, c, key) == nil {
		t.Fatal("gateway loop accepted")
	}
}
