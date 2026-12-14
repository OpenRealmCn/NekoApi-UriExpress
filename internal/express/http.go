package express

import (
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
	r.RemoteIPHeaders = []string{"X-Real-IP"}
	if err := r.SetTrustedProxies(s.cfg.Proxies); err != nil {
		return nil, err
	}
	r.Use(gin.CustomRecoveryWithWriter(nil, func(c *gin.Context, _ any) { fail(c, 500, "服务异常") }))
	r.Use(func(c *gin.Context) {
		c.Header("X-Content-Type-Options", "nosniff")
		c.Header("X-Frame-Options", "DENY")
		c.Header("Referrer-Policy", "no-referrer")
		c.Header("Cache-Control", "no-store")
		c.Header("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; frame-ancestors 'none'; base-uri 'none'")
		if c.Request.Method == "POST" {
			if c.GetHeader("X-UriExpress") != "1" || c.ContentType() != "application/json" {
				fail(c, 403, "请求来源无效")
				return
			}
			c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4096)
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
	r.GET("/api/config", func(c *gin.Context) {
		c.JSON(200, gin.H{
			"minimum": s.cfg.Minimum, "unit": s.cfg.QuotaPerUnit, "public_url": s.cfg.PublicURL,
			"cooldown_hours": s.cfg.ResetCooldown.Hours(), "session_minutes": int(s.cfg.SessionTTL.Minutes()),
		})
	})
	r.POST("/api/user/login", s.login("user"))
	r.POST("/api/admin/login", s.login("admin"))
	u := r.Group("/api/user", s.protected("user"))
	u.POST("/logout", s.logout("user"))
	u.GET("/me", s.me)
	u.POST("/reset", s.me)
	a := r.Group("/api/admin", s.protected("admin"))
	a.POST("/logout", s.logout("admin"))
	a.GET("/overview", s.overview)
	a.GET("/accounts", s.accounts)
	a.POST("/accounts/:uid", s.update)
	a.GET("/events", s.history)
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
	v := c.MustGet("session").(session)
	ctx := c.Request.Context()
	var a Account
	var err error
	if c.Request.Method == "POST" {
		a, err = s.change(ctx, Identity{UID: v.UID}, "reset", nil)
	} else {
		err = s.db.WithContext(ctx).First(&a, "uid = ?", v.UID).Error
	}
	if err != nil {
		problem(c, err)
		return
	}
	if a.Blocked {
		problem(c, errBlocked)
		return
	}
	stats, err := s.stats(c, v.UID)
	if err != nil {
		problem(c, err)
		return
	}
	c.JSON(200, gin.H{"profile": s.profile(a, v.CanRead), "stats": stats})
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
	c.JSON(200, gin.H{"total": total, "blocked": blocked, "stats": stats, "rpm": s.cfg.RPM,
		"newapi_url": s.cfg.NewAPIURL, "accelerated_url": s.cfg.AcceleratedURL,
		"retention": s.cfg.Retention, "cache_seconds": s.cfg.IdentityTTL.Seconds()})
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
	for _, acct := range list {
		profiles = append(profiles, s.profile(acct, true))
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
	a, err := s.change(c.Request.Context(), Identity{UID: uid}, in.Action, in.RPM)
	if err != nil {
		problem(c, err)
		return
	}
	c.JSON(200, s.profile(a, true))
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
