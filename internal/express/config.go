package express

import (
	"errors"
	"fmt"
	"math"
	"net/netip"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"
)

type UpstreamPair struct {
	NewAPIURL      string `yaml:"newapi_url" json:"newapi_url"`
	AcceleratedURL string `yaml:"accelerated_url" json:"accelerated_url"`
}

type Config struct {
	AccountRealm    string          `yaml:"account_realm"`
	Upstreams       []UpstreamPair  `yaml:"trusted_upstreams"`
	GatewayIngress  []string        `yaml:"gateway_ingress"`
	GatewayOnly     bool            `yaml:"-"`
	LocalHTTP       bool            `yaml:"allow_local_http"`
	Branding        Branding        `yaml:"branding"`
	InternalOrigin  string          `yaml:"internal_http_origin"`
	PublicURL       string          `yaml:"public_url"`
	NewAPIURL       string          `yaml:"newapi_url"`
	AcceleratedURL  string          `yaml:"accelerated_url"`
	QuotaPerUnit    int64           `yaml:"quota_per_unit"`
	Minimum         int64           `yaml:"minimum_usage"`
	ResetCooldown   time.Duration   `yaml:"reset_cooldown"`
	SessionTTL      time.Duration   `yaml:"session_ttl"`
	IdentityTTL     time.Duration   `yaml:"identity_ttl"`
	Timeout         time.Duration   `yaml:"newapi_timeout"`
	RPM             int             `yaml:"requests_per_minute"`
	DailyLimit      int64           `yaml:"daily_request_limit"`
	LinkLimit       int             `yaml:"link_limit"`
	CustomLimit     int             `yaml:"custom_limit"`
	Discount        int             `yaml:"discount"`
	Forwarding      []ForwardRule   `yaml:"forwarding"`
	PublicEndpoints PublicEndpoints `yaml:"public_endpoints"`
	HigherTiers     []Tier          `yaml:"vip_tiers"`
	Retention       int             `yaml:"log_retention_days"`
	SecureCookies   bool            `yaml:"secure_cookies"`
	Proxies         []string        `yaml:"trusted_proxies"`
}

func LoadConfig(name string) (Config, error) {
	c := Config{Minimum: -1, SecureCookies: true, Branding: Branding{Name: "UriExpress", Color: "#175cd3"},
		PublicEndpoints: defaultPublicEndpoints()}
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
	if c.AccountRealm == "" {
		c.AccountRealm = strings.ToLower(c.NewAPIURL)
	}
	if len(c.AccountRealm) > 255 || strings.TrimSpace(c.AccountRealm) == "" {
		return c, errors.New("account_realm 应为稳定的账户库标识，最多 255 字节")
	}
	if _, err := c.ingressPeers(); err != nil {
		return c, err
	}
	for _, pair := range c.Upstreams {
		check := c
		check.NewAPIURL, check.AcceleratedURL = pair.NewAPIURL, pair.AcceleratedURL
		if err := check.validate(); err != nil {
			return c, fmt.Errorf("trusted_upstreams: %w", err)
		}
	}
	return c, c.validate()
}

func (c Config) ingressPeers() ([]string, error) {
	var peers []string
	for _, raw := range c.GatewayIngress {
		ip, err := netip.ParseAddr(raw)
		if err != nil || ip.Zone() != "" || ip.IsUnspecified() {
			return nil, errors.New("gateway_ingress 仅允许直接连接网关的反向代理 IP")
		}
		peers = append(peers, ip.Unmap().String())
	}
	return peers, nil
}

// The deployment file owns the trust boundary. A live setting may only
// select an approved pair for this same identity provider.
func (c Config) pairs() []UpstreamPair {
	out := []UpstreamPair{{c.NewAPIURL, c.AcceleratedURL}}
	if c.InternalOrigin != "" {
		out = append(out, UpstreamPair{c.NewAPIURL, c.InternalOrigin + "/v1"},
			UpstreamPair{c.InternalOrigin, c.InternalOrigin + "/v1"})
	}
	return append(out, c.Upstreams...)
}

var originHost = regexp.MustCompile(`^[a-zA-Z0-9.-]+(:[0-9]{1,5})?$`)
var dockerOrigin = regexp.MustCompile(`^http://[a-zA-Z0-9][a-zA-Z0-9_-]{0,62}:[1-9][0-9]{0,4}$`)

func (c Config) usesExampleRelay() bool {
	return strings.EqualFold(c.AcceleratedURL, "https://upstream.example.com/v1")
}

func (c Config) validate() error {
	if err := c.Branding.validate(); err != nil {
		return err
	}
	// Only the deployment file can opt a named Docker service into HTTP.
	// The admin panel may select this exact origin, never a new HTTP host.
	if c.InternalOrigin != "" {
		u, err := url.Parse(c.InternalOrigin)
		if err != nil || !dockerOrigin.MatchString(c.InternalOrigin) || !strings.ContainsAny(u.Hostname(), "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ") {
			return errors.New("internal_http_origin 应为 http://容器名:端口，不含路径。")
		}
		port, _ := strconv.Atoi(u.Port())
		if port > 65535 {
			return errors.New("内网端口必须在 1 到 65535 之间。")
		}
	}
	if _, err := c.proxyRanges(); err != nil {
		return err
	}
	if !strings.HasSuffix(c.AcceleratedURL, "/v1") {
		return errors.New("加速上游地址必须以 /v1 结尾。")
	}
	for _, site := range []struct {
		label, raw string
		upstream   bool
	}{
		{"对外地址", c.PublicURL, false},
		{"New API 站点", c.NewAPIURL, true},
		{"加速上游", strings.TrimSuffix(c.AcceleratedURL, "/v1"), true},
	} {
		raw := site.raw
		if site.upstream && c.InternalOrigin != "" && raw == c.InternalOrigin {
			continue
		}
		u, e := url.Parse(raw)
		if e != nil || raw != u.Scheme+"://"+u.Host || (!originHost.MatchString(u.Host) && !dockerOrigin.MatchString(raw)) {
			return fmt.Errorf("%s：请检查主机名和端口，移除多余的路径、登录信息或参数。", site.label)
		}
		if port := u.Port(); port != "" {
			if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
				return fmt.Errorf("%s：端口必须在 1 到 65535 之间。", site.label)
			}
		}
		if u.Scheme == "https" || (c.LocalHTTP && u.Scheme == "http" && (u.Hostname() == "localhost" || u.Hostname() == "127.0.0.1")) {
			continue
		}
		if !site.upstream || u.Scheme != "http" || !dockerOrigin.MatchString(raw) {
			return fmt.Errorf("%s：请使用 HTTPS 地址。", site.label)
		}
		if c.InternalOrigin == "" {
			return fmt.Errorf("%s：尚未启用容器直连。请在 config.yaml 顶层设置 internal_http_origin（不含 /v1），确认容器共享网络后重建 app 和 gateway。", site.label)
		}
		return fmt.Errorf("%s：仅允许直连 %s，请核对容器名和端口。", site.label, c.InternalOrigin)
	}
	if strings.EqualFold(c.PublicURL, c.NewAPIURL) || strings.EqualFold(c.PublicURL, strings.TrimSuffix(c.AcceleratedURL, "/v1")) {
		return errors.New("对外地址不能与 New API 或加速上游相同。")
	}
	if c.QuotaPerUnit < 1 || c.QuotaPerUnit > 1e12 || c.ResetCooldown < 0 || c.SessionTTL < time.Minute ||
		c.SessionTTL > 24*time.Hour || c.IdentityTTL < 0 || c.IdentityTTL > 5*time.Minute ||
		c.Timeout < time.Second || c.Timeout > 25*time.Second || c.Retention < 1 || c.Retention > 3650 {
		return errors.New("请检查额度换算、冷却时间、会话时长、缓存时间、请求超时和日志保留天数。")
	}
	if len(c.HigherTiers) >= 20 {
		return errors.New("最多可设置 20 个会员等级。")
	}
	seen := make(map[string]bool)
	for _, rule := range c.Forwarding {
		if (rule.Path != "/v1" && rule.Path != "/v2" && rule.Path != "/api") || seen[rule.Path] {
			return errors.New("仅支持 /v1、/v2 和 /api，每条路径最多配置一次。")
		}
		seen[rule.Path] = true
		if rule.RPM < 0 || rule.RPM > 1000000 || rule.Daily < 0 || rule.Daily > 1e10 {
			return fmt.Errorf("%s 的每分钟上限应为 0–1,000,000，每日上限应为 0–100 亿。", rule.Path)
		}
	}
	if c.defaultPath() == "" {
		return errors.New("请至少启用一条转发路径。")
	}
	if err := c.PublicEndpoints.validate(); err != nil {
		return err
	}
	previous := int64(-1)
	for i, tier := range c.tiers() {
		if tier.Minimum <= previous || tier.Minimum > math.MaxInt64/c.QuotaPerUnit {
			return fmt.Errorf("请检查 VIP %d 的消费门槛。金额应从零或正整数开始，逐级递增。", i+1)
		}
		if tier.RPM < 0 || tier.RPM > 1000000 || tier.Daily < 0 || tier.Daily > 1e10 {
			return fmt.Errorf("VIP %d 的每分钟上限应为 0–1,000,000，每日上限应为 0–100 亿。", i+1)
		}
		if tier.LinkLimit < 1 || tier.LinkLimit > 50 || tier.CustomLimit < 0 || tier.CustomLimit > tier.LinkLimit {
			return fmt.Errorf("VIP %d 的链接总数应为 1–50，自定义名额不能为负或超过总数。", i+1)
		}
		if tier.Discount < 0 || tier.Discount > 99 {
			return fmt.Errorf("VIP %d 的加量折扣应为 0–99，0 表示原价。", i+1)
		}
		previous = tier.Minimum
	}
	return nil
}

func (c Config) threshold() int64 { return c.QuotaPerUnit * c.Minimum }

func (c Config) proxyRanges() ([]netip.Prefix, error) {
	if len(c.Proxies) > 64 {
		return nil, errors.New("可信代理不能超过 64 项。")
	}
	ranges := make([]netip.Prefix, 0, len(c.Proxies))
	for _, value := range c.Proxies {
		prefix, err := netip.ParsePrefix(value)
		if err != nil {
			ip, e := netip.ParseAddr(value)
			if e != nil || ip.Zone() != "" {
				return nil, errors.New("可信代理须为 IP 地址或 CIDR 网段，每行一项。")
			}
			prefix = netip.PrefixFrom(ip, ip.BitLen())
		}
		ranges = append(ranges, prefix)
	}
	return ranges, nil
}
