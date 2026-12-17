package express

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
)

// All links share a single budget per client IP. Only the authenticated
// gateway can supply the resolved address; never use the client's XFF.
func (s *Service) allowRead(c *gin.Context, cfg *liveConfig) bool {
	c.Set("viaGateway", true)
	key := "reads:" + cfg.clientIP(c)
	ctx := c.Request.Context()
	limited, err := s.over(ctx, key, cfg.PublicEndpoints.RPM)
	if err != nil {
		problem(c, err)
		return false
	}
	if limited {
		ttl := s.cache.TTL(ctx, s.digest("rate:"+key)).Val()
		c.Header("Retry-After", strconv.Itoa(max(1, int(ttl.Seconds()))))
		fail(c, 429, "此 IP 的查询次数已达上限，请稍后再试。")
		return false
	}
	return true
}

func (s *Service) publicRead(c *gin.Context) {
	if subtle.ConstantTimeCompare([]byte(c.GetHeader("X-Gateway-Secret")), []byte(s.gateway)) != 1 {
		c.Status(403)
		return
	}
	raw, query, _ := strings.Cut(c.GetHeader("X-Original-URI"), "?")
	m := routeRE.FindStringSubmatch(raw)
	cfg := s.active.Load()
	_, enabled := cfg.enabledRule("/api")
	if !enabled || m == nil || m[2] != "api" || (len(m[1]) != 32 && !validName(m[1])) {
		c.Status(404)
		return
	}
	path := "/api" + m[3]
	if !cfg.PublicEndpoints.Enabled || !slices.Contains(cfg.PublicEndpoints.Paths, path) {
		c.Header("WWW-Authenticate", `Bearer realm="UriExpress"`)
		c.JSON(401, gin.H{"error": gin.H{"type": "authentication_error", "code": "invalid_api_key",
			"message": "此接口需要同账户的 API 密钥。请设置请求头 Authorization: Bearer <API_KEY>。"}})
		return
	}
	params, err := url.ParseQuery(query)
	if err != nil || queryCredential(params) {
		c.Status(400)
		return
	}
	if !s.allowRead(c, cfg) {
		return
	}
	ctx := c.Request.Context()
	db := s.db.WithContext(ctx)
	a, err := accountByLink(db, m[1])
	if err != nil {
		problem(c, err)
		return
	}
	if _, err = cfg.activeMembership(db, a, m[1], time.Now()); err != nil {
		problem(c, err)
		return
	}
	if cfg.usesExampleRelay() || cfg != s.active.Load() {
		c.Status(http.StatusServiceUnavailable)
		return
	}
	status, body, err := s.publicJSON(ctx, cfg, path, params.Encode())
	if err != nil {
		fail(c, 502, "未能取得上游的公开数据，请稍后重试。")
		return
	}
	if cfg != s.active.Load() {
		problem(c, errStale)
		return
	}
	c.Header("Content-Security-Policy", "sandbox; default-src 'none'; frame-ancestors 'none'")
	c.Data(status, "application/json; charset=utf-8", body)
}

// Issue a new, credential-free GET. Client headers, body, cookies and any
// upstream cookies or redirects must not be part of a public response.
func (s *Service) publicJSON(ctx context.Context, cfg *liveConfig, path, query string) (int, []byte, error) {
	target := strings.TrimSuffix(cfg.AcceleratedURL, "/v1") + path
	var cacheKey string
	if query != "" {
		target += "?" + query
	} else if cfg.PublicEndpoints.CacheSeconds > 0 {
		cacheKey = s.digest("public:" + strconv.FormatUint(cfg.revision, 10) + ":" + strconv.Itoa(cfg.PublicEndpoints.CacheSeconds) + ":" + target)
		if b, err := s.cache.Get(ctx, cacheKey).Bytes(); err == nil && json.Valid(b) {
			return http.StatusOK, b, nil
		}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Accept", "application/json")
	res, err := cfg.origin.client.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer res.Body.Close()
	const maxSize = 4 << 20
	body, err := io.ReadAll(io.LimitReader(res.Body, maxSize+1))
	if err != nil || len(body) > maxSize || !json.Valid(body) || (res.StatusCode >= 300 && res.StatusCode < 400) {
		return 0, nil, errNewAPI
	}
	cc := strings.ToLower(strings.Join(res.Header.Values("Cache-Control"), ","))
	if cacheKey != "" && res.StatusCode == http.StatusOK && res.Header.Get("Set-Cookie") == "" &&
		!strings.Contains(cc, "private") && !strings.Contains(cc, "no-store") && !strings.Contains(cc, "no-cache") {
		var result struct {
			Success bool `json:"success"`
		}
		if json.Unmarshal(body, &result) == nil && result.Success {
			s.cache.Set(ctx, cacheKey, body, time.Duration(cfg.PublicEndpoints.CacheSeconds)*time.Second)
		}
	}
	return res.StatusCode, body, nil
}
