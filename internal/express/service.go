package express

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/redis/go-redis/v9"
	"golang.org/x/crypto/argon2"
	"golang.org/x/sync/singleflight"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type Service struct {
	cfg             Config
	db              *gorm.DB
	cache           *redis.Client
	active          atomic.Pointer[liveConfig]
	saveMu          sync.Mutex
	gateway, secret string
	group           singleflight.Group
	events          chan Event
}

func New(db *gorm.DB, cache *redis.Client, c Config, gateway, secret, username, password string) (*Service, error) {
	if len(gateway) < 32 || len(secret) < 32 || gateway == secret {
		return nil, errors.New("use separate GATEWAY_SECRET and HMAC_SECRET (32+ characters)")
	}
	if err := db.AutoMigrate(&Account{}, &Admin{}, &Event{}, &SettingsRow{}); err != nil {
		return nil, err
	}
	var count int64
	if err := db.Model(&Admin{}).Count(&count).Error; err != nil {
		return nil, err
	}
	if count == 0 {
		if username == "" || len(username) > 64 || len(password) < 12 {
			return nil, errors.New("first run requires INITIAL_ADMIN_USERNAME and INITIAL_ADMIN_PASSWORD (12+ characters)")
		}
		a := Admin{ID: 1, Name: username, Salt: []byte(token(16))}
		a.Hash = passwordHash(password, a.Salt)
		if err := db.Clauses(clause.OnConflict{DoNothing: true}).Create(&a).Error; err != nil {
			return nil, err
		}
	}
	s := &Service{cfg: c, db: db, cache: cache, gateway: gateway, secret: secret, events: make(chan Event, 2048)}
	if err := s.loadSettings(); err != nil {
		return nil, err
	}
	return s, nil
}

func passwordHash(password string, salt []byte) []byte {
	return argon2.IDKey([]byte(password), salt, 2, 64*1024, 2, 32)
}

func (s *Service) digest(data string) string {
	mac := hmac.New(sha256.New, []byte(s.secret))
	mac.Write([]byte(data))
	return "uri:" + hex.EncodeToString(mac.Sum(nil))
}

func (s *Service) lookup(ctx context.Context, cfg *liveConfig, key string, fresh bool) (Identity, error) {
	if !validKey.MatchString(key) {
		return Identity{}, errInvalid
	}
	k := s.digest("identity:" + cfg.NewAPIURL + ":" + strconv.FormatUint(cfg.revision, 10) + ":" + key)
	var id Identity
	if !fresh && cfg.IdentityTTL > 0 {
		if raw, e := s.cache.Get(ctx, k).Bytes(); e == nil && json.Unmarshal(raw, &id) == nil && id.UID > 0 && (id.Expires <= 0 || id.Expires > time.Now().Unix()) {
			return id, nil
		}
	}
	out, err, _ := s.group.Do(k, func() (any, error) {
		ctx, cancel := context.WithTimeout(context.Background(), cfg.Timeout)
		defer cancel()
		id, e := cfg.origin.Lookup(ctx, key)
		if e != nil {
			if e != errNewAPI {
				s.cache.Del(ctx, k)
			}
			return id, e
		}
		if cfg.IdentityTTL > 0 {
			raw, _ := json.Marshal(id)
			s.cache.Set(ctx, k, raw, cfg.IdentityTTL)
		}
		return id, nil
	})
	return out.(Identity), err
}

var countRequest = redis.NewScript(`
local n = redis.call('INCR', KEYS[1])
if n == 1 then redis.call('EXPIRE', KEYS[1], 60) end
return n`)

func (s *Service) over(ctx context.Context, key string, limit int) (bool, error) {
	if limit == 0 {
		return false, nil
	}
	n, err := countRequest.Run(ctx, s.cache, []string{s.digest("rate:" + key)}).Int()
	return n > limit, err
}

func (s *Service) Audit(ctx context.Context) {
	flush := time.NewTicker(time.Second)
	prune := time.NewTicker(time.Hour)
	defer flush.Stop()
	defer prune.Stop()
	buf := make([]Event, 0, 100)
	save := func() {
		if len(buf) > 0 && s.db.Create(&buf).Error != nil {
			log.Print("failed to write gateway statistics")
		}
		buf = buf[:0]
	}
	for {
		select {
		case ev := <-s.events:
			buf = append(buf, ev)
			if len(buf) == cap(buf) {
				save()
			}
		case <-flush.C:
			save()
		case <-prune.C:
			s.db.Where("created_at < ?", time.Now().AddDate(0, 0, -s.active.Load().Retention)).Delete(&Event{})
		case <-ctx.Done():
			for len(s.events) > 0 {
				buf = append(buf, <-s.events)
			}
			save()
			return
		}
	}
}
