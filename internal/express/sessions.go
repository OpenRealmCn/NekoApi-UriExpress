package express

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
	"gorm.io/gorm"
)

type session struct {
	UID     int64 `json:"uid"`
	CanRead bool  `json:"quota"`
}

func fail(c *gin.Context, status int, message string) {
	c.AbortWithStatusJSON(status, gin.H{"message": message})
}
func problem(c *gin.Context, e error) {
	switch {
	case errors.Is(e, errInvalid):
		fail(c, 401, e.Error())
	case errors.Is(e, errBlocked), errors.Is(e, errDenied), errors.Is(e, errUnverified):
		fail(c, 403, e.Error())
	case errors.Is(e, errReset):
		fail(c, 409, e.Error())
	case errors.Is(e, errNewAPI):
		fail(c, 503, e.Error())
	case errors.Is(e, gorm.ErrRecordNotFound):
		fail(c, 404, "没有找到对应账户")
	default:
		fail(c, 503, "服务暂时不可用，请稍后重试")
	}
}

func (s *Service) startSession(c *gin.Context, role string, v session, expires int64) {
	raw, _ := json.Marshal(v)
	sid := token(32)
	cfg := s.active.Load()
	ttl := cfg.SessionTTL
	if expires > 0 {
		ttl = min(ttl, time.Until(time.Unix(expires, 0)))
	}
	if ttl < time.Second {
		problem(c, errInvalid)
		return
	}
	ctx := c.Request.Context()
	if err := s.cache.Set(ctx, s.digest(role+":"+sid), raw, ttl).Err(); err != nil {
		problem(c, err)
		return
	}
	if old, _ := c.Cookie("uri_" + role); old != "" {
		s.cache.Del(ctx, s.digest(role+":"+old))
	}
	c.SetSameSite(http.SameSiteStrictMode)
	c.SetCookie("uri_"+role, sid, int(ttl.Seconds()), "/api/"+role, "", cfg.SecureCookies, true)
	c.Status(204)
}

func (s *Service) protected(role string) gin.HandlerFunc {
	return func(c *gin.Context) {
		sid, err := c.Cookie("uri_" + role)
		if err != nil || len(sid) != 64 {
			fail(c, 401, "请重新登录")
			return
		}
		key := s.digest(role + ":" + sid)
		raw, err := s.cache.Get(c.Request.Context(), key).Bytes()
		if err != nil && err != redis.Nil {
			problem(c, err)
			return
		}
		var v session
		if json.Unmarshal(raw, &v) != nil || v.UID <= 0 {
			fail(c, 401, "会话已过期，请重新登录")
			return
		}
		c.Set("session", v)
		c.Set("sid", key)
		c.Next()
	}
}
func (s *Service) logout(role string) gin.HandlerFunc {
	return func(c *gin.Context) {
		if err := s.cache.Del(c.Request.Context(), c.GetString("sid")).Err(); err != nil {
			problem(c, err)
			return
		}
		c.SetCookie("uri_"+role, "", -1, "/api/"+role, "", s.active.Load().SecureCookies, true)
		c.Status(204)
	}
}
func (s *Service) login(role string) gin.HandlerFunc {
	return func(c *gin.Context) {
		ctx := c.Request.Context()
		cfg := s.active.Load()
		limited, err := s.over(ctx, role+":"+cfg.clientIP(c), 10)
		if err != nil {
			problem(c, err)
			return
		}
		if limited {
			fail(c, 429, "验证过于频繁，请在 1 分钟后重试。")
			return
		}
		var in struct{ Key, Username, Password string }
		if c.ShouldBindJSON(&in) != nil {
			fail(c, 400, "登录信息格式错误")
			return
		}
		if role == "admin" {
			var a Admin
			if err := s.db.WithContext(ctx).First(&a).Error; err != nil {
				problem(c, err)
				return
			}
			if subtle.ConstantTimeCompare(a.Hash, passwordHash(in.Password, a.Salt)) != 1 || in.Username != a.Name {
				fail(c, 401, "用户名或密码不正确")
				return
			}
			s.startSession(c, role, session{UID: int64(a.ID)}, 0)
			return
		}
		id, err := s.lookup(ctx, cfg, strings.TrimSpace(in.Key), true)
		if err != nil {
			problem(c, err)
			return
		}
		if _, err = s.change(ctx, id, "bind", nil); err != nil {
			problem(c, err)
			return
		}
		s.startSession(c, role, session{UID: id.UID, CanRead: id.Used != nil}, id.Expires)
	}
}
