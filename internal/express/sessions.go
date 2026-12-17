package express

import (
	"context"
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
	UID      int64    `json:"uid"`
	CanRead  bool     `json:"quota"`
	Version  uint64   `json:"version"`
	ProofKey string   `json:"proof_key,omitempty"`
	Proof    string   `json:"proof,omitempty"`
	Balance  *Balance `json:"balance,omitempty"`
}

func fail(c *gin.Context, status int, message string) {
	c.AbortWithStatusJSON(status, gin.H{"message": message})
}
func problem(c *gin.Context, e error) {
	switch {
	case errors.Is(e, errBusy):
		c.Header("Retry-After", "1")
		fail(c, 429, e.Error())
	case errors.Is(e, errInvalid):
		fail(c, 401, e.Error())
	case errors.Is(e, errBlocked), errors.Is(e, errDenied), errors.Is(e, errUnverified):
		fail(c, 403, e.Error())
	case errors.Is(e, errReset), errors.Is(e, errLinkLimit), errors.Is(e, errNameLimit),
		errors.Is(e, errLinkGone), errors.Is(e, errNameTaken), errors.Is(e, errLastLink), errors.Is(e, errStale):
		fail(c, 409, e.Error())
	case errors.Is(e, errNewAPI):
		fail(c, 503, e.Error())
	case errors.Is(e, gorm.ErrRecordNotFound):
		fail(c, 404, "没有找到对应账户")
	default:
		fail(c, 503, "服务暂时不可用，请稍后重试")
	}
}

func (s *Service) checkProof(ctx context.Context, v session) error {
	proof, err := s.cache.Get(ctx, v.ProofKey).Result()
	if err != nil && err != redis.Nil {
		return err
	}
	if v.Proof == "" || proof != v.Proof {
		return errInvalid
	}
	return nil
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
	if role == "user" {
		// A concurrent rejection may have arrived while binding the account.
		if err := s.checkProof(ctx, v); err != nil {
			problem(c, err)
			return
		}
	}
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
		if json.Unmarshal(raw, &v) != nil || v.UID <= 0 || v.Version == 0 {
			fail(c, 401, "会话已过期，请重新登录")
			return
		}
		if role == "admin" {
			var a Admin
			if err := s.db.WithContext(c.Request.Context()).Select("id", "version").First(&a, v.UID).Error; err != nil {
				problem(c, err)
				return
			}
			if v.Version != a.Version {
				fail(c, 401, "管理员会话已失效，请重新登录")
				return
			}
		} else if err := s.checkProof(c.Request.Context(), v); err != nil {
			if errors.Is(err, errInvalid) {
				fail(c, 401, "密钥验证已失效，请重新登录")
			} else {
				problem(c, err)
			}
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
		var in struct {
			Key, Username, Password string
			Challenge               string `json:"challenge"`
			Consent                 bool   `json:"consent"`
		}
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
			hash, err := s.hash(in.Password, a.Salt)
			if err != nil {
				problem(c, err)
				return
			}
			if subtle.ConstantTimeCompare(a.Hash, hash) != 1 || in.Username != a.Name {
				s.auditAdmin(c, "admin_login", 401, 0)
				fail(c, 401, "用户名或密码不正确")
				return
			}
			s.startSession(c, role, session{UID: int64(a.ID), Version: a.Version}, 0)
			s.auditAdmin(c, "admin_login", c.Writer.Status(), int64(a.ID))
			return
		}
		key := strings.TrimSpace(in.Key)
		activate := c.FullPath() == "/api/user/activate"
		if activate && (!in.Consent || len(in.Challenge) != 32) {
			fail(c, 400, "请先阅读激活条款并确认本次调用。")
			return
		}
		id, err := s.lookup(ctx, cfg, key, true, "")
		if err == errUnverified && id.activationModel != "" {
			if !activate {
				s.offerActivation(c, cfg, key, id.activationModel)
				return
			}
			id, err = s.confirmActivation(c, cfg, key, id.activationModel, in.Challenge)
			if c.IsAborted() {
				return
			}
		}
		if err != nil {
			problem(c, err)
			return
		}
		s.policyMu.RLock()
		defer s.policyMu.RUnlock()
		if s.active.Load() != cfg {
			problem(c, errStale)
			return
		}
		a, err := s.change(ctx, id, "bind", nil)
		if err != nil {
			problem(c, err)
			return
		}
		s.startSession(c, role, session{UID: id.UID, CanRead: id.Used != nil, Version: a.SessionVersion, Balance: id.balance,
			ProofKey: s.digest("proof:" + key), Proof: id.proof}, id.Expires)
	}
}
