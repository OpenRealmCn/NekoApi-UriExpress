package express

import (
	"crypto/subtle"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
)

const routeID = `[a-f0-9]{32}`

var baseRE = regexp.MustCompile(`^/` + routeID + `/v1/?$`)
var routeRE = regexp.MustCompile(`^/(` + routeID + `)(/v1/[a-zA-Z0-9._~:@+/-]+)$`)
var protocolRE = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)

// Give the same public instructions for every well-formed path, including
// expired ones. Only a request to an actual endpoint verifies access.
func baseURLInfo(c *gin.Context) {
	if !baseRE.MatchString(c.Request.URL.EscapedPath()) {
		c.Status(http.StatusNotFound)
		return
	}
	c.Header("Vary", "Accept")
	if c.NegotiateFormat(gin.MIMEJSON, gin.MIMEHTML) == gin.MIMEHTML {
		c.Redirect(http.StatusFound, "/docs")
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"message": "这是客户端的 Base URL。请使用同一账户的 API 密钥请求此地址下的 /models，验证连接。",
		"docs":    "/docs",
	})
}

// Derive exactly one credential, then rebuild the upstream headers and path.
// Do not let a second auth mechanism silently override the verified bearer.
func credentials(h http.Header, q url.Values) (string, string) {
	for name := range q {
		if strings.EqualFold(name, "key") || strings.EqualFold(name, "api_key") || strings.EqualFold(name, "access_token") {
			return "", ""
		}
	}
	var keys, protocols []string
	for _, v := range h.Values("Authorization") {
		p := strings.Fields(v)
		if len(p) != 2 || !strings.EqualFold(p[0], "bearer") {
			return "", ""
		}
		keys = append(keys, p[1])
	}
	for _, name := range []string{"X-Api-Key", "X-Goog-Api-Key"} {
		keys = append(keys, h.Values(name)...)
	}
	for _, p := range strings.Split(strings.Join(h.Values("Sec-WebSocket-Protocol"), ","), ",") {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		if !protocolRE.MatchString(p) {
			return "", ""
		}
		if v, ok := strings.CutPrefix(p, "openai-insecure-api-key."); ok {
			keys = append(keys, v)
		} else {
			protocols = append(protocols, p)
		}
	}
	if len(keys) != 1 || !validKey.MatchString(keys[0]) || h.Get("Mj-Api-Secret") != "" {
		return "", ""
	}
	return keys[0], strings.Join(protocols, ", ")
}

func (s *Service) authorize(c *gin.Context) {
	if subtle.ConstantTimeCompare([]byte(c.GetHeader("X-Gateway-Secret")), []byte(s.gateway)) != 1 {
		c.Status(403)
		return
	}
	raw, query, _ := strings.Cut(c.GetHeader("X-Original-URI"), "?")
	m := routeRE.FindStringSubmatch(raw)
	if m == nil || strings.Contains(raw, "//") || strings.Contains(raw, "/./") || strings.Contains(raw, "/..") || strings.HasSuffix(raw, "/.") {
		c.Status(404)
		return
	}
	q, err := url.ParseQuery(query)
	if err != nil {
		c.Status(400)
		return
	}
	key, protocols := credentials(c.Request.Header, q)
	if key == "" {
		c.Status(401)
		return
	}
	ctx := c.Request.Context()
	var a Account
	start := time.Now()
	if err = s.db.WithContext(ctx).First(&a, "route = ?", m[1]).Error; err != nil {
		problem(c, err)
		return
	}
	event := Event{UID: a.UID, Action: "auth", Resource: strings.SplitN(m[2], "/", 4)[2]}
	switch event.Resource {
	case "models", "chat", "completions", "responses", "messages", "embeddings", "files", "batches", "audio", "images", "videos", "rerank", "moderations", "realtime":
	default:
		event.Resource = "other"
	}
	defer func() {
		event.Status = c.Writer.Status()
		event.Latency = time.Since(start).Milliseconds()
		select {
		case s.events <- event:
		default:
			s.dropped.Add(1)
		}
	}()
	cfg := s.active.Load()
	if a.Blocked {
		c.Status(403)
		return
	}
	if cfg.usesExampleRelay() {
		c.Status(http.StatusServiceUnavailable)
		return
	}
	id, err := s.lookup(ctx, cfg, key, false, m[1])
	if err != nil {
		problem(c, err)
		return
	}
	if id.UID != a.UID {
		c.Status(403)
		return
	}
	s.policyMu.RLock()
	defer s.policyMu.RUnlock()
	if cfg != s.active.Load() {
		problem(c, errStale)
		return
	}
	// A cached key may have an older snapshot than another key of the same
	// account. Only advance cumulative spend here; a fresh login reconciles it.
	if id.Used != nil && (a.Used == nil || *id.Used > *a.Used) {
		result := s.db.WithContext(ctx).Model(&Account{}).
			Where("uid = ? AND policy_version = ? AND (used IS NULL OR used < ?)", a.UID, a.PolicyVersion, *id.Used).
			Updates(map[string]any{"used": *id.Used, "policy_version": a.PolicyVersion + 1})
		if result.Error != nil {
			problem(c, result.Error)
			return
		}
		if err := s.db.WithContext(ctx).First(&a, "uid = ? AND route = ?", a.UID, m[1]).Error; err != nil {
			problem(c, err)
			return
		}
	}
	now := time.Now()
	membership := a.membership(cfg.Config, now)
	if membership == nil {
		c.Status(403)
		return
	}
	retry, err := s.consume(ctx, a, membership, now)
	if err != nil {
		problem(c, err)
		return
	}
	if retry > 0 {
		c.Header("Retry-After", strconv.Itoa(retry))
		c.Status(429)
		return
	}
	path := m[2]
	if tail := q.Encode(); tail != "" {
		path += "?" + tail
	}
	c.Header("X-Relay-URI", path)
	relay, _ := url.Parse(cfg.AcceleratedURL)
	target := relay.Scheme + "://" + relay.Host
	if cfg.AcceleratedURL == s.cfg.AcceleratedURL {
		target = relay.Scheme + "://uri_relay"
	}
	c.Header("X-Relay-Target", target)
	c.Header("X-Relay-Host", relay.Host)
	c.Header("X-Relay-Name", relay.Hostname())
	c.Header("X-Relay-Authorization", "Bearer "+key)
	c.Header("X-Relay-Protocols", protocols)
	c.Status(204)
}
