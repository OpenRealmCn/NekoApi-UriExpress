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
	policyMu        sync.RWMutex
	namespace       string
	passwords       chan struct{}
	lookups         chan struct{}
	streams         chan struct{}
	dropped         atomic.Uint64
	gateway, secret string
	group           singleflight.Group
	events          chan Event
	pay             PaymentProvider
}

func New(db *gorm.DB, cache *redis.Client, c Config, gateway, secret, username, password string) (*Service, error) {
	if len(gateway) < 32 || len(secret) < 32 || gateway == secret {
		return nil, errors.New("use separate GATEWAY_SECRET and HMAC_SECRET (32+ characters)")
	}
	if err := db.AutoMigrate(&Account{}, &Link{}, &Admin{}, &Event{}, &SettingsRow{}); err != nil {
		return nil, err
	}
	if err := migrateBilling(db); err != nil {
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
	s := &Service{cfg: c, db: db, cache: cache, gateway: gateway, secret: secret, events: make(chan Event, 2048),
		passwords: make(chan struct{}, 2), lookups: make(chan struct{}, 32), streams: make(chan struct{}, 512)}
	if err := s.loadSettings(); err != nil {
		return nil, err
	}
	// Older deployments stored the only address on accounts. Keep it as
	// the first-link pointer and import it without changing the public URL.
	if err := db.Exec(`INSERT INTO links (uid, route, reset_at)
		SELECT a.uid, a.route, a.reset_at FROM accounts a
		LEFT JOIN links l ON l.uid = a.uid WHERE a.route IS NOT NULL AND l.id IS NULL`).Error; err != nil {
		return nil, err
	}
	return s, nil
}

func passwordHash(password string, salt []byte) []byte {
	return argon2.IDKey([]byte(password), salt, 2, 64*1024, 2, 32)
}

func (s *Service) digest(data string) string {
	mac := hmac.New(sha256.New, []byte(s.secret))
	mac.Write([]byte(s.namespace + ":" + data))
	return "uri:" + hex.EncodeToString(mac.Sum(nil))
}

var errBusy = errors.New("验证繁忙，请稍后重试。")

func (s *Service) hash(password string, salt []byte) ([]byte, error) {
	select {
	case s.passwords <- struct{}{}:
		defer func() { <-s.passwords }()
		return passwordHash(password, salt), nil
	default:
		return nil, errBusy
	}
}

func (s *Service) lookup(ctx context.Context, cfg *liveConfig, key string, fresh bool, route string) (Identity, error) {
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
	if route != "" {
		limited, err := s.over(ctx, "lookup:"+route, 180)
		if err != nil {
			return Identity{}, err
		}
		if limited {
			return Identity{}, errBusy
		}
	}
	result := s.group.DoChan(k, func() (any, error) {
		select {
		case s.lookups <- struct{}{}:
			defer func() { <-s.lookups }()
		default:
			return Identity{}, errBusy
		}
		ctx, cancel := context.WithTimeout(context.Background(), cfg.Timeout)
		defer cancel()
		id, e := cfg.origin.Lookup(ctx, key)
		proofKey := s.digest("proof:" + key)
		if e != nil {
			if e != errNewAPI {
				// An upstream response may arrive just as the lookup deadline expires.
				cleanup, finish := context.WithTimeout(context.Background(), 2*time.Second)
				defer finish()
				if err := s.cache.Del(cleanup, k, proofKey).Err(); err != nil {
					log.Print("failed to revoke key sessions in Redis")
					return Identity{}, err
				}
			}
			return id, e
		}
		// Capture the generation before releasing this key's singleflight.
		// A later denial must also revoke a login still waiting for MySQL.
		tx := s.cache.TxPipeline()
		tx.SetNX(ctx, proofKey, token(16), 24*time.Hour)
		proof := tx.GetEx(ctx, proofKey, 24*time.Hour)
		if cfg.IdentityTTL > 0 {
			raw, _ := json.Marshal(id)
			tx.Set(ctx, k, raw, cfg.IdentityTTL)
		}
		if _, err := tx.Exec(ctx); err != nil {
			return Identity{}, err
		}
		id.proof = proof.Val()
		return id, nil
	})
	select {
	case <-ctx.Done():
		return Identity{}, ctx.Err()
	case r := <-result:
		return r.Val.(Identity), r.Err
	}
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
			log.Printf("failed to write %d gateway events", len(buf))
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
			if n := s.dropped.Swap(0); n > 0 {
				log.Printf("dropped %d gateway events: queue full", n)
			}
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
