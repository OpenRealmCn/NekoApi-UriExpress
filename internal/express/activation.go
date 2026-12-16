package express

import (
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
)

const activationPending = "该密钥近期已提交过激活请求。请稍后重新验证账户，或在 New API 查看调用记录。24 小时内不会重复发送。"

// Neither the confirmation ticket nor the charge guard contains a plaintext
// credential. A changed model, key or origin must trigger a new confirmation.
func (s *Service) activationTicket(cfg *liveConfig, key, model, challenge string) string {
	return s.digest("activate:" + strconv.FormatUint(cfg.revision, 10) + ":" + cfg.NewAPIURL + ":" + key + ":" + challenge + ":" + model)
}

func (s *Service) offerActivation(c *gin.Context, cfg *liveConfig, key, model string) {
	ctx := c.Request.Context()
	if n, err := s.cache.Exists(ctx, s.digest("hi:"+key)).Result(); err != nil {
		problem(c, err)
		return
	} else if n != 0 {
		fail(c, 409, activationPending)
		return
	}
	challenge := token(16)
	if err := s.cache.Set(ctx, s.activationTicket(cfg, key, model, challenge), "1", 5*time.Minute).Err(); err != nil {
		problem(c, err)
		return
	}
	c.AbortWithStatusJSON(403, gin.H{
		"message":    "当前密钥暂无调用记录。可选择自动激活，或自行在 New API 调用一次后重新验证。",
		"activation": gin.H{"model": model, "challenge": challenge},
	})
}

func (s *Service) confirmActivation(c *gin.Context, cfg *liveConfig, key, model, challenge string) (Identity, error) {
	ctx := c.Request.Context()
	if s.active.Load() != cfg {
		return Identity{}, errStale
	}
	if err := s.cache.GetDel(ctx, s.activationTicket(cfg, key, model, challenge)).Err(); err != nil {
		if err == redis.Nil {
			fail(c, 409, "确认已过期或可用模型已变化，请重新验证账户。")
			return Identity{}, nil
		}
		return Identity{}, err
	}
	ok, err := s.cache.SetNX(ctx, s.digest("hi:"+key), "1", 24*time.Hour).Result()
	if err != nil {
		return Identity{}, err
	}
	if !ok {
		fail(c, 409, activationPending)
		return Identity{}, nil
	}
	// Keep the guard even after timeout: the upstream may have billed the request.
	if err := cfg.origin.sendHi(ctx, key, model); err != nil {
		fail(c, 502, "未能确认本次激活结果，系统不会自动重试。请查看 New API 调用记录后重新验证。")
		return Identity{}, nil
	}
	id, err := s.lookup(ctx, cfg, key, true, "")
	if err == errUnverified {
		fail(c, 409, activationPending)
	}
	return id, err
}
