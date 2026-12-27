package express

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// The read-only deployment file is the baseline. A single versioned row holds
// the last validated business settings, independently of image upgrades.
type SettingsRow struct {
	ID        uint `gorm:"primaryKey"`
	Revision  uint64
	Payload   string `gorm:"type:mediumtext"`
	Realm     string `gorm:"size:255"`
	Namespace string `gorm:"size:32"`
}

type settings struct {
	Branding        *Branding        `json:"branding"`
	PublicURL       string           `json:"public_url"`
	NewAPIURL       string           `json:"newapi_url"`
	AcceleratedURL  string           `json:"accelerated_url"`
	Unit            int64            `json:"unit"`
	Cooldown        int64            `json:"cooldown_seconds"`
	Session         int64            `json:"session_seconds"`
	Identity        int64            `json:"cache_seconds"`
	Timeout         int64            `json:"timeout_ms"`
	Retention       int              `json:"retention"`
	Tiers           []Tier           `json:"tiers"`
	Forwarding      []ForwardRule    `json:"forwarding"`
	PublicEndpoints *PublicEndpoints `json:"public_endpoints"`
	SecureCookies   *bool            `json:"secure_cookies"`
	Proxies         []string         `json:"trusted_proxies"`
}

func (c Config) settings() settings {
	c.PublicEndpoints.Paths = append([]string{}, c.PublicEndpoints.Paths...)
	return settings{
		Branding:  &c.Branding,
		PublicURL: c.PublicURL, NewAPIURL: c.NewAPIURL, AcceleratedURL: c.AcceleratedURL,
		Unit: c.QuotaPerUnit, Cooldown: int64(c.ResetCooldown / time.Second),
		Session: int64(c.SessionTTL / time.Second), Identity: int64(c.IdentityTTL / time.Second),
		Timeout: c.Timeout.Milliseconds(), Retention: c.Retention, Tiers: c.tiers(),
		Forwarding: c.rules(), PublicEndpoints: &c.PublicEndpoints,
		SecureCookies: &c.SecureCookies, Proxies: append([]string{}, c.Proxies...),
	}
}

func (v settings) apply(c Config) (Config, error) {
	approved := c.pairs()
	// Rows created before branding support inherit the file's defaults.
	if v.Branding != nil {
		c.Branding = *v.Branding
		c.Branding.Name = strings.TrimSpace(c.Branding.Name)
		c.Branding.Announcement = strings.TrimSpace(c.Branding.Announcement)
	}
	if v.SecureCookies == nil || v.Proxies == nil {
		return c, errors.New("请提供 Cookie 和可信代理设置。")
	}
	c.SecureCookies, c.Proxies = *v.SecureCookies, nil
	for _, entry := range v.Proxies {
		if value := strings.TrimSpace(entry); value != "" {
			c.Proxies = append(c.Proxies, value)
		}
	}
	if len(v.Tiers) == 0 {
		return c, errors.New("至少保留一个基础会员等级。")
	}
	if v.Cooldown < 0 || v.Cooldown > 31536000 || v.Session < 60 || v.Session > 86400 ||
		v.Identity < 0 || v.Identity > 300 || v.Timeout < 1000 || v.Timeout > 25000 {
		return c, errors.New("重置冷却不得超过 365 天，会话时长为 1 分钟至 24 小时，缓存为 0–300 秒，超时为 1–25 秒。")
	}
	c.PublicURL, c.NewAPIURL, c.AcceleratedURL = v.PublicURL, v.NewAPIURL, v.AcceleratedURL
	c.QuotaPerUnit, c.Retention = v.Unit, v.Retention
	c.ResetCooldown = time.Duration(v.Cooldown) * time.Second
	c.SessionTTL = time.Duration(v.Session) * time.Second
	c.IdentityTTL = time.Duration(v.Identity) * time.Second
	c.Timeout = time.Duration(v.Timeout) * time.Millisecond
	base := v.Tiers[0]
	c.Minimum, c.RPM, c.DailyLimit, c.HigherTiers = base.Minimum, base.RPM, base.Daily, v.Tiers[1:]
	c.LinkLimit, c.CustomLimit, c.Discount = base.LinkLimit, base.CustomLimit, base.Discount
	if v.Forwarding != nil {
		c.Forwarding = v.Forwarding
	}
	if v.PublicEndpoints != nil {
		c.PublicEndpoints = *v.PublicEndpoints
	}
	if err := c.validate(); err != nil {
		return c, err
	}
	if !slices.Contains(approved, UpstreamPair{c.NewAPIURL, c.AcceleratedURL}) {
		return c, errors.New("查询和转发地址组合未获部署授权，请先在 config.yaml 的 trusted_upstreams 中登记同一账户库的地址。")
	}
	return c, nil
}

type liveConfig struct {
	Config
	brand    Branding
	logo     []byte
	revision uint64
	custom   bool
	origin   *NewAPI
	changed  chan struct{}
	proxies  []netip.Prefix
}

func (s *Service) activate(c Config, row SettingsRow) {
	if c.usesExampleRelay() {
		log.Print("accelerated_url 仍为示例地址，转发暂不可用。请在管理后台的「站点与线路」设置加速上游")
	}
	ranges, _ := c.proxyRanges() // validated before publishing
	brand, logo := c.Branding.public()
	next := &liveConfig{
		Config: c, revision: row.Revision, custom: row.Payload != "",
		origin: newAPI(c), changed: make(chan struct{}), proxies: ranges,
		brand: brand, logo: logo,
	}
	if old := s.active.Swap(next); old != nil {
		close(old.changed)
	}
}

// Read the immutable proxy list for this request. Updating Gin's shared
// engine in-place would race with other requests.
func (cfg *liveConfig) clientIP(c *gin.Context) string {
	remote := c.RemoteIP()
	peer, err := netip.ParseAddr(remote)
	if err != nil {
		return remote
	}
	if ip, err := netip.ParseAddr(c.GetHeader("X-Real-IP")); err == nil && ip.Zone() == "" {
		if c.GetBool("viaGateway") {
			return ip.Unmap().String()
		}
		for _, prefix := range cfg.proxies {
			if prefix.Contains(peer.Unmap()) {
				return ip.Unmap().String()
			}
		}
	}
	return peer.Unmap().String()
}

func (s *Service) loadSettings() error {
	row := SettingsRow{ID: 1}
	if err := s.db.Clauses(clause.OnConflict{DoNothing: true}).Create(&row).Error; err != nil {
		return err
	}
	cfg := s.cfg
	if err := s.db.First(&row, 1).Error; err != nil {
		return err
	}
	if row.Payload != "" {
		var v settings
		if err := json.Unmarshal([]byte(row.Payload), &v); err != nil {
			return err
		}
		var err error
		if cfg, err = v.apply(cfg); err != nil {
			return err
		}
	}
	// Claim an existing pre-upgrade database only after validating its settings.
	if err := s.db.Model(&SettingsRow{}).Where("id = 1 AND (namespace IS NULL OR namespace = '')").
		Updates(map[string]any{"realm": s.cfg.AccountRealm, "namespace": token(16)}).Error; err != nil {
		return err
	}
	var binding SettingsRow
	if err := s.db.Select("realm", "namespace").First(&binding, 1).Error; err != nil {
		return err
	}
	if binding.Realm != s.cfg.AccountRealm || binding.Namespace == "" {
		return errors.New("account_realm 与现有账户库不一致；不同账户库必须使用独立的 UriExpress 数据库")
	}
	s.namespace = binding.Namespace
	s.activate(cfg, row)
	return nil
}

func (cfg *liveConfig) public() gin.H {
	return gin.H{
		"branding": cfg.brand,
		"revision": cfg.revision, "minimum": cfg.Minimum, "unit": cfg.QuotaPerUnit,
		"public_url": cfg.PublicURL, "cooldown_hours": cfg.ResetCooldown.Hours(),
		"session_minutes": int(cfg.SessionTTL.Minutes()), "tiers": cfg.tiers(), "forwarding": cfg.rules(),
		"public_paths":    cfg.publicPaths(),
		"balance_exempt":  cfg.PublicEndpoints.BalanceExempt,
		"read_rpm_per_ip": cfg.PublicEndpoints.RPM,
	}
}

func (s *Service) adminSettings(c *gin.Context) {
	cfg := s.active.Load()
	c.JSON(200, gin.H{
		"revision": cfg.revision, "custom": cfg.custom, "values": cfg.settings(),
		"defaults": s.cfg.settings(), "internal_http_origin": s.cfg.InternalOrigin,
		"trusted_upstreams": s.cfg.pairs(),
		"public_catalog":    publicCatalog,
	})
}

var errStale = errors.New("配置已更新。请重新加载后再保存。")

func (s *Service) saveSettings(c *gin.Context) {
	var in struct {
		Revision *uint64   `json:"revision"`
		Values   *settings `json:"values"`
		Restore  bool      `json:"restore"`
		Password string    `json:"password"`
	}
	dec := json.NewDecoder(c.Request.Body)
	dec.DisallowUnknownFields()
	if dec.Decode(&in) != nil || dec.Decode(&struct{}{}) != io.EOF || in.Revision == nil || (in.Values == nil) != in.Restore {
		fail(c, 400, "请提交完整的设置或选择恢复文件默认值。")
		return
	}
	s.saveMu.Lock()
	defer s.saveMu.Unlock()
	prev := s.active.Load()
	if *in.Revision != prev.revision {
		fail(c, 409, errStale.Error())
		return
	}
	row := SettingsRow{ID: 1, Revision: prev.revision + 1}
	next := s.cfg
	action := "settings_restore"
	if !in.Restore {
		if in.Values.Branding == nil {
			in.Values.Branding = &prev.Branding
		}
		if in.Values.Forwarding == nil {
			in.Values.Forwarding = prev.rules()
		}
		if in.Values.PublicEndpoints == nil {
			in.Values.PublicEndpoints = &prev.PublicEndpoints
		}
		var err error
		if next, err = in.Values.apply(next); err != nil {
			fail(c, 400, err.Error())
			return
		}
		data, err := json.Marshal(next.settings())
		if err != nil {
			problem(c, err)
			return
		}
		row.Payload, action = string(data), "settings_save"
	}
	ctx := c.Request.Context()
	uid := c.MustGet("session").(session).UID
	if next.PublicURL != prev.PublicURL || next.NewAPIURL != prev.NewAPIURL || next.AcceleratedURL != prev.AcceleratedURL ||
		next.SecureCookies != prev.SecureCookies || !slices.Equal(next.Proxies, prev.Proxies) || !slices.Equal(next.rules(), prev.rules()) ||
		!next.PublicEndpoints.equal(prev.PublicEndpoints) {
		limited, err := s.over(ctx, "settings:"+prev.clientIP(c), 5)
		if err != nil {
			problem(c, err)
			return
		}
		if limited {
			fail(c, 429, "验证过于频繁，请稍后重试。")
			return
		}
		var admin Admin
		if err := s.db.WithContext(ctx).First(&admin, uid).Error; err != nil {
			problem(c, err)
			return
		}
		hash, err := s.hash(in.Password, admin.Salt)
		if err != nil {
			problem(c, err)
			return
		}
		if subtle.ConstantTimeCompare(hash, admin.Hash) != 1 {
			s.auditAdmin(c, "settings_verify", 403, uid)
			fail(c, 403, "修改站点或安全设置需要验证当前管理员密码。")
			return
		}
	}
	s.policyMu.Lock()
	defer s.policyMu.Unlock()
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		r := tx.Model(&SettingsRow{}).Where("id = 1 AND revision = ?", prev.revision).
			Select("revision", "payload").Updates(row)
		if r.Error != nil {
			return r.Error
		}
		if r.RowsAffected != 1 {
			return errStale
		}
		return tx.Create(&Event{UID: uid, ActorID: uid, Action: action, Resource: fmt.Sprintf("v%d", row.Revision), Detail: settingsDiff(prev.Config, next), Status: 200}).Error
	})
	if errors.Is(err, errStale) {
		fail(c, 409, err.Error())
		return
	}
	if err != nil {
		problem(c, err)
		return
	}
	s.activate(next, row)
	s.adminSettings(c)
}

// Public clients receive only the same fields as /api/config. Reconnecting
// always starts with the current snapshot, including after a rolling restart.
func (s *Service) configStream(c *gin.Context) {
	select {
	case s.streams <- struct{}{}:
		defer func() { <-s.streams }()
	default:
		problem(c, errBusy)
		return
	}
	c.Header("Content-Type", "text/event-stream")
	c.Header("X-Accel-Buffering", "no")
	tick := time.NewTicker(15 * time.Second)
	defer tick.Stop()
	rc := http.NewResponseController(c.Writer)
	var sent *liveConfig
	for {
		cfg := s.active.Load()
		_ = rc.SetWriteDeadline(time.Now().Add(30 * time.Second))
		message := ": ping\n\n"
		if cfg != sent {
			data, _ := json.Marshal(cfg.public())
			message = "data: " + string(data) + "\n\n"
			sent = cfg
		}
		if _, err := io.WriteString(c.Writer, message); err != nil {
			return
		}
		c.Writer.Flush()
		select {
		case <-c.Request.Context().Done():
			return
		case <-cfg.changed:
		case <-tick.C:
		}
	}
}
