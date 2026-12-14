package express

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type Account struct {
	UID          int64      `gorm:"primaryKey;autoIncrement:false" json:"uid"`
	Used         *int64     `json:"used"`
	Route        *string    `gorm:"size:32;uniqueIndex" json:"-"`
	Blocked      bool       `json:"blocked"`
	Granted      bool       `json:"granted"`
	RPM          *int       `json:"rpm"`
	MinuteWindow int64      `gorm:"not null;default:0" json:"-"`
	MinuteCount  int64      `gorm:"not null;default:0" json:"-"`
	DayWindow    int64      `gorm:"not null;default:0" json:"-"`
	DayCount     int64      `gorm:"not null;default:0" json:"-"`
	ResetAt      *time.Time `json:"reset_at"`
	UpdatedAt    time.Time  `json:"updated_at"`
}
type Event struct {
	ID        uint64    `json:"id"`
	UID       int64     `gorm:"index" json:"uid"`
	Action    string    `gorm:"size:40;index" json:"action"`
	Resource  string    `gorm:"size:64" json:"resource"`
	Status    int       `json:"status"`
	Latency   int64     `json:"latency_ms"`
	CreatedAt time.Time `gorm:"index" json:"created_at"`
}
type Admin struct {
	ID   uint
	Name string `gorm:"size:64"`
	Salt []byte `json:"-"`
	Hash []byte `json:"-"`
}

func token(n int) string {
	buf := make([]byte, n)
	rand.Read(buf)
	return hex.EncodeToString(buf)
}

func (a Account) eligible(c Config) bool {
	return !a.Blocked && (a.Granted || c.Minimum == 0 || (a.Used != nil && *a.Used >= c.threshold()))
}

type Profile struct {
	Account
	Base       string      `json:"base_url"`
	Eligible   bool        `json:"eligible"`
	NextReset  *time.Time  `json:"next_reset"`
	Membership *Membership `json:"membership"`
}

func (cfg Config) profile(a Account, canRead bool) Profile {
	p := Profile{Account: a, Eligible: a.eligible(cfg), Membership: a.membership(cfg, time.Now())}
	if p.Eligible && a.Route != nil {
		p.Base = cfg.PublicURL + "/" + *a.Route + "/v1"
	}
	if a.ResetAt != nil {
		next := a.ResetAt.Add(cfg.ResetCooldown)
		p.NextReset = &next
	}
	if !canRead {
		p.Used = nil
	}
	return p
}

var (
	errReset   = errors.New("当前无法重置地址。请刷新页面，查看服务状态和下次可重置时间。")
	errBlocked = errors.New("该账户的加速服务已停用。如需恢复，请联系管理员。")
)

// Each account owns one nullable unique path. Both issuing and rotating
// paths lock the same row, so a concurrent login cannot resurrect an old one.
func (s *Service) change(ctx context.Context, id Identity, action string, rpm *int) (Account, error) {
	cfg := s.active.Load().Config
	var a Account
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if action == "bind" {
			if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&Account{UID: id.UID}).Error; err != nil {
				return err
			}
		}
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&a, "uid = ?", id.UID).Error; err != nil {
			return err
		}
		now := time.Now()
		switch action {
		case "bind", "issue":
			if a.Blocked {
				return errBlocked
			}
			if id.Used != nil {
				a.Used = id.Used
			}
		case "block":
			a.Blocked = true
		case "unblock":
			a.Blocked = false
		case "grant":
			a.Granted = true
		case "revoke":
			a.Granted = false
		case "limit":
			a.RPM = rpm
		case "reset", "admin_reset":
			if !a.eligible(cfg) || a.Route == nil || (action == "reset" && a.ResetAt != nil && a.ResetAt.Add(cfg.ResetCooldown).After(now)) {
				return errReset
			}
			a.Route = nil
			a.ResetAt = &now
		default:
			return errors.New("invalid action")
		}
		if a.eligible(cfg) && a.Route == nil {
			path := token(16)
			a.Route = &path
		}
		if err := tx.Save(&a).Error; err != nil {
			return err
		}
		ev := Event{UID: a.UID, Action: action, Status: 200}
		return tx.Create(&ev).Error
	})
	return a, err
}
