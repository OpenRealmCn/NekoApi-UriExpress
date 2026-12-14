package express

import (
	"errors"
	"fmt"
	"math"
	"net/url"
	"os"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"
)

type Config struct {
	PublicURL      string        `yaml:"public_url"`
	NewAPIURL      string        `yaml:"newapi_url"`
	AcceleratedURL string        `yaml:"accelerated_url"`
	QuotaPerUnit   int64         `yaml:"quota_per_unit"`
	Minimum        int64         `yaml:"minimum_usage"`
	ResetCooldown  time.Duration `yaml:"reset_cooldown"`
	SessionTTL     time.Duration `yaml:"session_ttl"`
	IdentityTTL    time.Duration `yaml:"identity_ttl"`
	Timeout        time.Duration `yaml:"newapi_timeout"`
	RPM            int           `yaml:"requests_per_minute"`
	Retention      int           `yaml:"log_retention_days"`
	SecureCookies  bool          `yaml:"secure_cookies"`
	Proxies        []string      `yaml:"trusted_proxies"`
}

func LoadConfig(name string) (Config, error) {
	c := Config{Minimum: -1, SecureCookies: true}
	f, err := os.Open(name)
	if err != nil {
		return c, err
	}
	defer f.Close()
	dec := yaml.NewDecoder(f)
	dec.KnownFields(true)
	if err = dec.Decode(&c); err != nil {
		return c, err
	}
	if !strings.HasSuffix(c.AcceleratedURL, "/v1") {
		return c, errors.New("accelerated_url must end with /v1")
	}
	for _, raw := range []string{c.PublicURL, c.NewAPIURL, strings.TrimSuffix(c.AcceleratedURL, "/v1")} {
		u, e := url.Parse(raw)
		if e != nil || u.Hostname() == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" || u.ForceQuery ||
			(u.Scheme != "https" && !(u.Scheme == "http" && (u.Hostname() == "localhost" || u.Hostname() == "127.0.0.1" || u.Hostname() == "::1"))) {
			return c, fmt.Errorf("public_url and newapi_url require HTTPS origins without a path (HTTP only on localhost)")
		}
	}
	if strings.EqualFold(c.PublicURL, c.NewAPIURL) || c.QuotaPerUnit < 1 || c.Minimum < 0 || c.Minimum > math.MaxInt64/c.QuotaPerUnit ||
		c.ResetCooldown < 0 || c.SessionTTL < time.Minute || c.SessionTTL > 24*time.Hour || c.IdentityTTL < 0 || c.IdentityTTL > 5*time.Minute ||
		c.Timeout < time.Second || c.Timeout > 25*time.Second || c.RPM < 0 || c.Retention < 1 || c.Retention > 3650 {
		return c, errors.New("invalid origins, quota, duration, limit or retention in config")
	}
	return c, nil
}

func (c Config) threshold() int64 { return c.QuotaPerUnit * c.Minimum }
