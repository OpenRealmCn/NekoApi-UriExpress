package express

import (
	"crypto/subtle"
	"io/fs"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
)

func (s *Service) Handler(assets fs.FS) (http.Handler, error) {
	gin.SetMode(gin.ReleaseMode)
	r := gin.New()
	if err := r.SetTrustedProxies(nil); err != nil {
		return nil, err
	}
	r.Use(gin.CustomRecoveryWithWriter(nil, func(c *gin.Context, _ any) { fail(c, 500, "服务异常") }))
	r.Use(func(c *gin.Context) {
		path := c.Request.URL.Path
		if s.cfg.GatewayOnly && path != "/healthz" && path != "/internal/auth" {
			if subtle.ConstantTimeCompare([]byte(c.GetHeader("X-UriExpress-Peer")), []byte(peerToken(s.gateway))) != 1 {
				c.AbortWithStatus(403)
				return
			}
			c.Set("viaGateway", true)
		}
		c.Request.Header.Del("X-UriExpress-Peer")
		c.Header("X-Content-Type-Options", "nosniff")
		c.Header("X-Frame-Options", "DENY")
		c.Header("Referrer-Policy", "no-referrer")
		if strings.HasPrefix(c.Request.URL.Path, "/assets/") {
			// Vite includes a content hash in JS, CSS and font filenames.
			c.Header("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			c.Header("Cache-Control", "no-store")
		}
		c.Header("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; frame-ancestors 'none'; base-uri 'none'")
		payCallback := path == "/api/pay/notify" || path == "/api/pay/return"
		mutating := c.Request.Method == "POST" || c.Request.Method == "DELETE"
		if mutating && !payCallback {
			if c.GetHeader("X-UriExpress") != "1" || c.ContentType() != "application/json" {
				fail(c, 403, "请求来源无效")
				return
			}
			limit := int64(4096)
			if c.Request.URL.Path == "/api/admin/settings" {
				limit = 160 << 10
			}
			if strings.HasPrefix(c.Request.URL.Path, "/api/admin/billing") {
				limit = 64 << 10
			}
			c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, limit)
		}
		c.Next()
	})
	r.GET("/healthz", func(c *gin.Context) {
		db, err := s.db.DB()
		if err != nil || db.PingContext(c.Request.Context()) != nil || s.cache.Ping(c.Request.Context()).Err() != nil {
			c.Status(503)
			return
		}
		c.Status(204)
	})
	r.GET("/internal/auth", s.authorize)
	r.GET("/internal/public", s.publicRead)
	r.GET("/internal/traffic", s.reportTraffic)
	r.POST("/internal/traffic", s.reportTraffic)
	for _, path := range []string{"", "/v1", "/v2"} {
		for _, suffix := range []string{"", "/"} {
			r.Match([]string{http.MethodGet, http.MethodHead}, "/:route"+path+suffix, s.baseURLInfo)
		}
	}
	r.GET("/api/config", func(c *gin.Context) { c.JSON(200, s.active.Load().public()) })
	r.GET("/api/config/stream", s.configStream)
	r.GET("/api/branding/:file", s.brandLogo)
	r.POST("/api/user/login", s.login("user"))
	r.POST("/api/user/activate", s.login("user"))
	r.POST("/api/admin/login", s.login("admin"))
	r.GET("/api/pay/notify", s.payNotify)
	r.POST("/api/pay/notify", s.payNotify)
	r.GET("/api/pay/return", s.payReturn)
	u := r.Group("/api/user", s.protected("user"))
	u.POST("/logout", s.logout("user"))
	u.GET("/me", s.me)
	u.POST("/reset", s.editLink("reset"))
	u.POST("/links", s.editLink("create"))
	u.POST("/links/delete", s.editLink("delete"))
	u.GET("/billing", s.userBilling)
	u.POST("/orders", s.createOrder)
	u.GET("/orders", s.userOrders)
	u.GET("/orders/:no", s.userOrder)
	a := r.Group("/api/admin", s.protected("admin"))
	a.POST("/logout", s.logout("admin"))
	a.POST("/password", s.rotatePassword)
	a.GET("/overview", s.overview)
	a.GET("/settings", s.adminSettings)
	a.POST("/settings", s.saveSettings)
	a.GET("/accounts", s.accounts)
	a.POST("/accounts/:uid", s.update)
	a.GET("/events", s.history)
	a.GET("/billing/products", s.adminProducts)
	a.POST("/billing/products", s.saveProduct)
	a.DELETE("/billing/products/:id", s.deleteProduct)
	a.GET("/billing/channels", s.adminChannels)
	a.POST("/billing/channels", s.saveChannel)
	a.DELETE("/billing/channels/:id", s.deleteChannel)
	a.GET("/billing/orders", s.adminOrders)
	a.POST("/billing/reconcile", s.adminReconcile)
	a.POST("/billing/orders/:out_trade_no/fulfill", s.manualFulfill)
	a.DELETE("/billing/orders/:out_trade_no", s.deleteOrder)
	a.GET("/billing/settings", s.adminBillingSettings)
	a.POST("/billing/settings", s.saveBillingSettings)
	a.GET("/billing/entitlements", s.adminEntitlements)
	a.POST("/billing/entitlements", s.adjustEntitlement)
	if assets != nil {
		r.StaticFS("/assets", http.FS(mustSub(assets, "assets")))
		for _, path := range []string{"/", "/dashboard", "/docs", "/admin"} {
			r.GET(path, func(c *gin.Context) { c.FileFromFS("/", http.FS(assets)) })
		}
	}
	return r, nil
}
func mustSub(f fs.FS, dir string) fs.FS {
	sub, err := fs.Sub(f, dir)
	if err != nil {
		panic(err)
	}
	return sub
}

func (s *Service) me(c *gin.Context) {
	cfg := s.active.Load()
	v := c.MustGet("session").(session)
	ctx := c.Request.Context()
	var a Account
	err := s.db.WithContext(ctx).First(&a, "uid = ?", v.UID).Error
	if err != nil {
		problem(c, err)
		return
	}
	if a.Blocked {
		problem(c, errBlocked)
		return
	}
	if v.Version != a.SessionVersion {
		fail(c, 401, "账户会话已失效，请重新登录")
		return
	}
	if a.Route == nil && a.eligible(cfg.Config) {
		a, err = s.change(ctx, Identity{UID: v.UID}, "issue", nil)
		if err != nil {
			problem(c, err)
			return
		}
		if v.Version != a.SessionVersion {
			fail(c, 401, "账户会话已失效，请重新登录")
			return
		}
	}
	// An admin reset might have invalidated this session after loading a.
	db := s.db.WithContext(ctx)
	valid := db.Model(&Account{}).Select("uid").Where("uid = ? AND session_version = ?", v.UID, v.Version)
	links, err := accountLinks(db.Where("uid IN (?)", valid), v.UID)
	if err != nil {
		problem(c, err)
		return
	}
	profile := cfg.profile(a, v.CanRead, links)
	profile.Balance = v.Balance
	if boost, err := s.boostOf(ctx, v.UID, time.Now()); err == nil && (boost.Enabled || len(boost.Items) > 0) {
		profile.Boost = &boost
		if v.CanRead {
			profile.Membership = applyBoost(profile.Membership, boost)
			profile.Links = cfg.linkViews(links, profile.Membership)
		}
	}
	if !v.CanRead {
		c.JSON(200, gin.H{"profile": profile, "stats": nil})
		return
	}
	stats, err := s.stats(c, v.UID)
	if err != nil {
		problem(c, err)
		return
	}
	c.JSON(200, gin.H{"profile": profile, "stats": stats})
}

type Stats struct {
	Total   int64   `json:"total"`
	Passed  int64   `json:"passed"`
	Latency float64 `json:"latency"`
}

func (s *Service) stats(c *gin.Context, uid int64) (Stats, error) {
	var v Stats
	q := s.db.WithContext(c.Request.Context()).Model(&Event{}).Where("action = ? AND created_at >= ?", "auth", time.Now().Add(-24*time.Hour))
	if uid > 0 {
		q = q.Where("uid = ?", uid)
	}
	err := q.Select("COUNT(*) AS total, COALESCE(SUM(CASE WHEN status=204 THEN 1 ELSE 0 END),0) AS passed, COALESCE(AVG(latency),0) AS latency").Scan(&v).Error
	return v, err
}

func (s *Service) overview(c *gin.Context) {
	var total, blocked int64
	q := s.db.WithContext(c.Request.Context()).Model(&Account{})
	if err := q.Count(&total).Error; err != nil {
		problem(c, err)
		return
	}
	if err := q.Where("blocked = ?", true).Count(&blocked).Error; err != nil {
		problem(c, err)
		return
	}
	stats, err := s.stats(c, 0)
	if err != nil {
		problem(c, err)
		return
	}
	cfg := s.active.Load()
	c.JSON(200, gin.H{"total": total, "blocked": blocked, "stats": stats, "rpm": cfg.RPM,
		"newapi_url": cfg.NewAPIURL, "accelerated_url": cfg.AcceleratedURL,
		"retention": cfg.Retention, "cache_seconds": cfg.IdentityTTL.Seconds()})
}

func page(c *gin.Context) int {
	n, _ := strconv.Atoi(c.Query("page"))
	return min(1000000, max(0, n)) * 20
}
func (s *Service) accounts(c *gin.Context) {
	var list []Account
	var total int64
	q := s.db.WithContext(c.Request.Context()).Model(&Account{})
	if uid := strings.TrimSpace(c.Query("uid")); uid != "" {
		q = q.Where("uid = ?", uid)
	}
	if err := q.Count(&total).Order("updated_at DESC, uid DESC").Offset(page(c)).Limit(20).Find(&list).Error; err != nil {
		problem(c, err)
		return
	}
	profiles := make([]Profile, 0, len(list))
	cfg := s.active.Load()
	var uids []int64
	for _, acct := range list {
		uids = append(uids, acct.UID)
	}
	var links []Link
	if err := s.db.WithContext(c.Request.Context()).Where("uid IN ?", uids).Order("id").Find(&links).Error; err != nil {
		problem(c, err)
		return
	}
	byAccount := make(map[int64][]Link)
	for _, link := range links {
		byAccount[link.UID] = append(byAccount[link.UID], link)
	}
	for _, acct := range list {
		profiles = append(profiles, cfg.profile(acct, true, byAccount[acct.UID]))
	}
	c.JSON(200, gin.H{"total": total, "items": profiles})
}
func (s *Service) update(c *gin.Context) {
	uid, err := strconv.ParseInt(c.Param("uid"), 10, 64)
	var in struct {
		Action string `json:"action"`
		RPM    *int   `json:"rpm"`
	}
	if err != nil || uid <= 0 || c.ShouldBindJSON(&in) != nil || in.RPM != nil && (*in.RPM < 0 || *in.RPM > 1000000) {
		fail(c, 400, "账户或限流参数错误")
		return
	}
	switch in.Action {
	case "block", "unblock", "grant", "revoke", "admin_reset", "limit":
	default:
		fail(c, 400, "无效操作")
		return
	}
	actor := c.MustGet("session").(session)
	a, err := s.changeAs(c.Request.Context(), Identity{UID: uid}, in.Action, in.RPM, actor.UID)
	if err != nil {
		problem(c, err)
		return
	}
	links, err := accountLinks(s.db.WithContext(c.Request.Context()), uid)
	if err != nil {
		problem(c, err)
		return
	}
	c.JSON(200, s.active.Load().profile(a, true, links))
}
func (s *Service) history(c *gin.Context) {
	var list []Event
	var total int64
	q := s.db.WithContext(c.Request.Context()).Model(&Event{})
	if uid := c.Query("uid"); uid != "" {
		q = q.Where("uid = ?", uid)
	}
	if c.Query("type") == "audit" {
		q = q.Where("action <> ?", "auth")
	} else {
		q = q.Where("action = ?", "auth")
	}
	if status := c.Query("status"); status != "" {
		q = q.Where("status = ?", status)
	}
	if err := q.Count(&total).Order("id DESC").Offset(page(c)).Limit(20).Find(&list).Error; err != nil {
		problem(c, err)
		return
	}
	c.JSON(200, gin.H{"total": total, "items": list})
}
