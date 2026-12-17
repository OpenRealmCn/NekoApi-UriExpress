package express

import (
	"crypto/subtle"
	"fmt"
	"log"
	"slices"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

func (s *Service) auditAdmin(c *gin.Context, action string, status int, actor int64) {
	ev := Event{Action: action, ActorID: actor, Status: status}
	if err := s.db.WithContext(c.Request.Context()).Create(&ev).Error; err != nil {
		log.Printf("admin audit write failed: action=%s status=%d", action, status)
	}
}

func accountDiff(old, next Account) string {
	format := func(rpm *int) string {
		if rpm == nil {
			return "tier"
		}
		return strconv.Itoa(*rpm)
	}
	return fmt.Sprintf("blocked=%t→%t granted=%t→%t rpm=%s→%s", old.Blocked, next.Blocked,
		old.Granted, next.Granted, format(old.RPM), format(next.RPM))
}

// Only record the names of affected settings, never URLs, credentials,
// proxy addresses, brand content or image data.
func settingsDiff(old, next Config) string {
	var changed []string
	add := func(name string, yes bool) {
		if yes {
			changed = append(changed, name)
		}
	}
	add("public_url", old.PublicURL != next.PublicURL)
	add("newapi_url", old.NewAPIURL != next.NewAPIURL)
	add("accelerated_url", old.AcceleratedURL != next.AcceleratedURL)
	add("secure_cookies", old.SecureCookies != next.SecureCookies)
	add("proxies", !slices.Equal(old.Proxies, next.Proxies))
	add("tiers", !slices.Equal(old.tiers(), next.tiers()))
	add("forwarding", !slices.Equal(old.rules(), next.rules()))
	add("public_endpoints", !old.PublicEndpoints.equal(next.PublicEndpoints))
	add("unit", old.QuotaPerUnit != next.QuotaPerUnit)
	add("branding", old.Branding != next.Branding)
	add("session", old.SessionTTL != next.SessionTTL)
	add("cache", old.IdentityTTL != next.IdentityTTL)
	add("timeout", old.Timeout != next.Timeout)
	add("retention", old.Retention != next.Retention)
	add("cooldown", old.ResetCooldown != next.ResetCooldown)
	return strings.Join(changed, ", ")
}

func (s *Service) rotatePassword(c *gin.Context) {
	var in struct {
		Current string `json:"current_password"`
		Next    string `json:"new_password"`
	}
	if c.ShouldBindJSON(&in) != nil || len(in.Next) < 12 || len(in.Next) > 256 || in.Current == in.Next {
		fail(c, 400, "新密码须为 12–256 字节，且与当前密码不同。")
		return
	}
	ctx := c.Request.Context()
	v := c.MustGet("session").(session)
	limited, err := s.over(ctx, "password:"+strconv.FormatInt(v.UID, 10), 5)
	if err != nil {
		problem(c, err)
		return
	}
	if limited {
		fail(c, 429, "验证过于频繁，请稍后重试。")
		return
	}
	var a Admin
	if err := s.db.WithContext(ctx).First(&a, v.UID).Error; err != nil {
		problem(c, err)
		return
	}
	current, err := s.hash(in.Current, a.Salt)
	if err != nil {
		problem(c, err)
		return
	}
	if subtle.ConstantTimeCompare(a.Hash, current) != 1 {
		s.auditAdmin(c, "password_change", 403, v.UID)
		fail(c, 403, "当前管理员密码不正确。")
		return
	}
	salt := []byte(token(16))
	hash, err := s.hash(in.Next, salt)
	if err != nil {
		problem(c, err)
		return
	}
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		result := tx.Model(&Admin{}).Where("id = ? AND version = ?", v.UID, v.Version).
			Updates(map[string]any{"version": v.Version + 1, "salt": salt, "hash": hash})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return errInvalid
		}
		return tx.Create(&Event{ActorID: v.UID, Action: "password_change", Status: 204}).Error
	})
	if err != nil {
		problem(c, err)
		return
	}
	// The committed version invalidates all existing sessions, even if
	// Redis becomes unavailable immediately after this transaction.
	s.cache.Del(ctx, c.GetString("sid"))
	c.SetCookie("uri_admin", "", -1, "/api/admin", "", s.active.Load().SecureCookies, true)
	c.Status(204)
}
