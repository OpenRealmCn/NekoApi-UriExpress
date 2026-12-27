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
	"gorm.io/gorm"
)

var baseRE = regexp.MustCompile(`^/(` + routeID + `)(/(?:v1|v2))?/?$`)

// Some clients append a version; others only append the endpoint name.
// Only recognized model endpoints get a default version. Never infer /api.
const modelEndpoints = `models|chat|completions|responses|messages|embeddings|files|batches|audio|images|videos|rerank|moderations|realtime|fine_tuning|assistants|threads|vector_stores|uploads`

// Allow one extra slash only at the join between the copied URL and the
// client's path. The forwarded URI is rebuilt from the validated segments.
var routeRE = regexp.MustCompile(`^/(` + routeID + `)/{1,2}([a-zA-Z0-9._~:@+-]+)(/[a-zA-Z0-9._~:@+/-]*)?$`)
var modelEndpointRE = regexp.MustCompile(`^(?:` + modelEndpoints + `)$`)
var protocolRE = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)

// Give the same public instructions for every well-formed path, including
// expired ones. Only a request to an actual endpoint verifies access.
func (s *Service) baseURLInfo(c *gin.Context) {
	m := baseRE.FindStringSubmatch(c.Request.URL.EscapedPath())
	if m == nil || (len(m[1]) != 32 && !validName(m[1])) {
		c.Status(http.StatusNotFound)
		return
	}
	cfg := s.active.Load()
	if _, ok := cfg.enabledRule(m[2]); m[2] != "" && !ok {
		c.Status(http.StatusNotFound)
		return
	}
	c.Header("Vary", "Accept")
	if c.NegotiateFormat(gin.MIMEJSON, gin.MIMEHTML) == gin.MIMEHTML {
		c.Redirect(http.StatusFound, "/docs")
		return
	}
	message := "这是客户端的 Base URL。请用同一账户的 API 密钥请求已开放的接口。"
	if version := cfg.defaultPath(); version != "/api" {
		message += "示例：" + version + "/models。"
	}
	c.JSON(http.StatusOK, gin.H{
		"message": message,
		"docs":    "/docs",
	})
}

func queryCredential(q url.Values) bool {
	for name := range q {
		if strings.EqualFold(name, "key") || strings.EqualFold(name, "api_key") || strings.EqualFold(name, "access_token") {
			return true
		}
	}
	return false
}

// Derive exactly one credential, then rebuild the upstream headers and path.
// Do not let a second auth mechanism silently override the verified bearer.
func credentials(h http.Header, q url.Values) (string, string) {
	if queryCredential(q) {
		return "", ""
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

func accountByLink(db *gorm.DB, route string) (Account, error) {
	var a Account
	err := db.Where("uid = (?)", db.Model(&Link{}).Select("uid").Where("route = ?", route)).First(&a).Error
	return a, err
}

// Cached public responses are subject to the same suspension, membership
// and custom-link limits as an authenticated request.
func (cfg Config) activeMembership(db *gorm.DB, a Account, route string, now time.Time) (*Membership, error) {
	m := a.membership(cfg, now)
	if m == nil || a.Route == nil {
		return nil, errDenied
	}
	if len(route) == 32 && *a.Route == route {
		return m, nil
	}
	links, err := accountLinks(db, a.UID)
	if err != nil {
		return nil, err
	}
	for _, link := range cfg.linkViews(links, m) {
		if link.Route == route && link.Active {
			return m, nil
		}
	}
	return nil, errDenied
}

func (cfg Config) relayPath(head, tail string) (ForwardRule, string, bool) {
	if head == "dashboard" && (tail == "/billing/subscription" || tail == "/billing/usage") {
		rule, ok := cfg.enabledRule("/v1")
		return rule, "/dashboard" + tail, ok
	}
	if modelEndpointRE.MatchString(head) {
		version := cfg.defaultPath()
		if version == "/api" {
			return ForwardRule{}, "", false
		}
		rule, ok := cfg.enabledRule(version)
		return rule, "/" + head + tail, ok
	}
	rule, ok := cfg.enabledRule("/" + head)
	return rule, tail, ok && (head == "api" || len(tail) > 1)
}

func (s *Service) authorize(c *gin.Context) {
	if subtle.ConstantTimeCompare([]byte(c.GetHeader("X-Gateway-Secret")), []byte(s.gateway)) != 1 {
		c.Status(403)
		return
	}
	raw, query, _ := strings.Cut(c.GetHeader("X-Original-URI"), "?")
	m := routeRE.FindStringSubmatch(raw)
	if m == nil || strings.Contains(m[3], "//") || strings.Contains(raw, "/./") || strings.Contains(raw, "/..") || strings.HasSuffix(raw, "/.") {
		c.Status(404)
		return
	}
	cfg := s.active.Load()
	rule, endpoint, enabled := cfg.relayPath(m[2], m[3])
	if !enabled || (len(m[1]) != 32 && !validName(m[1])) {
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
	// New API's canonical read-only usage endpoint includes the trailing
	// slash. Resolve it here instead of forwarding a redirect to the client.
	read := c.GetHeader("X-Original-Method") == http.MethodGet
	if read && rule.Path == "/api" && endpoint == "/usage/token" {
		endpoint += "/"
	}
	balance := read && ((rule.Path == "/api" && endpoint == "/usage/token/") ||
		(rule.Path == "/v1" && (endpoint == "/dashboard/billing/subscription" || endpoint == "/dashboard/billing/usage")))
	exempt := balance && cfg.PublicEndpoints.BalanceExempt
	if exempt && !s.allowRead(c, cfg) {
		return
	}
	ctx := c.Request.Context()
	start := time.Now()
	db := s.db.WithContext(ctx)
	a, err := accountByLink(db, m[1])
	if err != nil {
		problem(c, err)
		return
	}
	resource, _, _ := strings.Cut(strings.TrimPrefix(endpoint, "/"), "/")
	event := Event{UID: a.UID, Action: "auth", Resource: resource}
	if !modelEndpointRE.MatchString(event.Resource) {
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
	// These requests skip the conditional quota write. Check the binding
	// again in case the link was rotated or suspended during the lookup.
	if exempt {
		a, err = accountByLink(db, m[1])
		if err != nil {
			problem(c, err)
			return
		}
		if a.UID != id.UID || a.Blocked {
			c.Status(403)
			return
		}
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
		if err := db.First(&a, "uid = ?", a.UID).Error; err != nil {
			problem(c, err)
			return
		}
	}
	now := time.Now()
	membership, err := cfg.activeMembership(db, a, m[1], now)
	if err != nil {
		problem(c, err)
		return
	}
	boost, boostErr := s.boostOf(ctx, a.UID, now)
	if boostErr != nil {
		problem(c, boostErr)
		return
	}
	membership = applyBoost(membership, boost)
	settings := s.billingSettings()
	if settings.MaxRequestBytes > 0 {
		if n, err := strconv.ParseInt(c.GetHeader("X-Original-Length"), 10, 64); err == nil && n > settings.MaxRequestBytes {
			c.Status(413)
			return
		}
	}
	stream := strings.EqualFold(c.GetHeader("X-Original-Upgrade"), "websocket") ||
		strings.Contains(strings.ToLower(c.GetHeader("X-Original-Accept")), "text/event-stream")
	if !exempt {
		retry, err := s.consume(ctx, a, membership, now, rule)
		if err != nil {
			problem(c, err)
			return
		}
		if retry > 0 && membership.Daily > 0 {
			var current Account
			if err := db.Where("uid = ?", a.UID).First(&current).Error; err == nil {
				_, day := windows(now)
				minute, _ := windows(now)
				pathMinute, pathDay := current.pathCounts(rule.Path, now)
				rpmRoom := membership.RPM == 0 || current.MinuteWindow != minute || current.MinuteCount < int64(membership.RPM)
				pathRPMRoom := rule.RPM == 0 || current.MinuteWindow != minute || pathMinute < int64(rule.RPM)
				pathDailyRoom := rule.Daily == 0 || current.DayWindow != day || pathDay < rule.Daily
				if current.DayWindow == day && current.DayCount >= membership.Daily && rpmRoom && pathRPMRoom && pathDailyRoom {
					paidMember := *membership
					paidMember.Daily = 0
					paidRetry, payErr := s.consume(ctx, a, &paidMember, now, rule)
					if payErr != nil {
						problem(c, payErr)
						return
					}
					if paidRetry == 0 {
						ok, payErr := s.consumePaidRequest(ctx, a.UID, now)
						if payErr != nil {
							problem(c, payErr)
							return
						}
						if ok {
							retry = 0
						}
					} else {
						retry = paidRetry
					}
				}
			}
		}
		if retry > 0 {
			c.Header("Retry-After", strconv.Itoa(retry))
			c.Status(429)
			return
		}
		if stream && membership.Daily > 0 && membership.DailyUsed >= membership.Daily && boost.RequestRemaining <= 0 {
			ok, _ := s.trafficAvailable(ctx, a.UID, now)
			if !ok {
				c.Header("Retry-After", "60")
				c.Status(429)
				return
			}
		}
		if ok, err := s.trafficAvailable(ctx, a.UID, now); err != nil {
			problem(c, err)
			return
		} else if !ok {
			c.Header("Retry-After", "60")
			c.Status(429)
			return
		}
	}
	path := rule.Path + endpoint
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
	c.Header("X-Relay-UID", strconv.FormatInt(a.UID, 10))
	if exempt {
		c.Header("X-Relay-Bill", "0")
	} else {
		c.Header("X-Relay-Bill", "1")
	}
	c.Status(204)
}
