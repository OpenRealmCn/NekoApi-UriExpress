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

var routeRE = regexp.MustCompile(`^/([a-f0-9]{32})(/v1/[a-zA-Z0-9._~:@+/-]+)$`)
var protocolRE = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)

// Derive exactly one credential, then rebuild the upstream headers and path.
// Do not let a second auth mechanism silently override the verified bearer.
func credentials(h http.Header, q url.Values) (string, string) {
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
	keys = append(keys, q["key"]...)
	q.Del("key")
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
		}
	}()
	if !a.eligible(s.cfg) {
		c.Status(403)
		return
	}
	id, err := s.lookup(ctx, key, false)
	if err != nil {
		problem(c, err)
		return
	}
	if id.UID != a.UID {
		c.Status(403)
		return
	}
	limit := s.cfg.RPM
	if a.RPM != nil {
		limit = *a.RPM
	}
	limited, err := s.over(ctx, "uid:"+strconv.FormatInt(a.UID, 10), limit)
	if err != nil {
		problem(c, err)
		return
	}
	if limited {
		c.Status(429)
		return
	}
	path := m[2]
	if tail := q.Encode(); tail != "" {
		path += "?" + tail
	}
	c.Header("X-Relay-URI", path)
	c.Header("X-Relay-Authorization", "Bearer "+key)
	c.Header("X-Relay-Protocols", protocols)
	c.Status(204)
}
