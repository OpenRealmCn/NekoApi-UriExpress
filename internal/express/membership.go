package express

import (
	"context"
	"time"
)

type Tier struct {
	Minimum int64 `yaml:"minimum_usage" json:"minimum"`
	RPM     int   `yaml:"requests_per_minute" json:"rpm"`
	Daily   int64 `yaml:"daily_request_limit" json:"daily_limit"`
}

func (c Config) tiers() []Tier {
	return append([]Tier{{Minimum: c.Minimum, RPM: c.RPM, Daily: c.DailyLimit}}, c.HigherTiers...)
}

type Membership struct {
	Tier
	Level          int       `json:"level"`
	Next           *Tier     `json:"next"`
	MinuteUsed     int64     `json:"minute_used"`
	DailyUsed      int64     `json:"daily_used"`
	DailyRemaining *int64    `json:"daily_remaining"`
	ResetsAt       time.Time `json:"resets_at"`
}

// Window IDs are independent of the container and database time zones.
const dayOffset = 8 * 3600

func windows(now time.Time) (int64, int64) {
	return now.Unix() / 60, (now.Unix() + dayOffset) / 86400
}

func (a Account) membership(cfg Config, now time.Time) *Membership {
	if !a.eligible(cfg) {
		return nil
	}
	tiers := cfg.tiers()
	m := &Membership{Level: 1, Tier: tiers[0]}
	for i, t := range tiers[1:] {
		if a.Used == nil || *a.Used < t.Minimum*cfg.QuotaPerUnit {
			m.Next = &t
			break
		}
		m.Level, m.Tier = i+2, t
	}
	if a.RPM != nil {
		m.RPM = *a.RPM
	}
	minute, day := windows(now)
	if a.MinuteWindow == minute {
		m.MinuteUsed = a.MinuteCount
	}
	if a.DayWindow == day {
		m.DailyUsed = a.DayCount
	}
	if m.Daily > 0 {
		left := max(0, m.Daily-m.DailyUsed)
		m.DailyRemaining = &left
	}
	m.ResetsAt = time.Unix((day+1)*86400-dayOffset, 0).UTC()
	return m
}

// Check and advance both windows in one conditional write. The counter
// expressions precede their window assignments because MySQL evaluates SET
// left to right. Even unlimited tiers count usage when switching policy.
func (s *Service) consume(ctx context.Context, a Account, m *Membership, now time.Time) (int, error) {
	minute, day := windows(now)
	result := s.db.WithContext(ctx).Exec(`UPDATE accounts SET
		minute_count = CASE WHEN minute_window = ? THEN minute_count + 1 ELSE 1 END,
		day_count = CASE WHEN day_window = ? THEN day_count + 1 ELSE 1 END,
		minute_window = ?, day_window = ?
		WHERE uid = ? AND route = ? AND blocked = ? AND policy_version = ?
		AND minute_window <= ? AND day_window <= ?
		AND (? = 0 OR minute_window < ? OR minute_count < ?)
		AND (? = 0 OR day_window < ? OR day_count < ?)`,
		minute, day, minute, day, a.UID, *a.Route, false, a.PolicyVersion, minute, day,
		m.RPM, minute, m.RPM, m.Daily, day, m.Daily)
	if result.Error != nil || result.RowsAffected == 1 {
		return 0, result.Error
	}
	var current Account
	if err := s.db.WithContext(ctx).Where("uid = ? AND route = ?", a.UID, *a.Route).First(&current).Error; err != nil {
		return 0, err
	}
	if current.Blocked {
		return 0, errBlocked
	}
	if current.PolicyVersion != a.PolicyVersion {
		return 0, errDenied
	}
	until := (minute + 1) * 60
	if m.Daily > 0 && current.DayWindow == day && current.DayCount >= m.Daily {
		until = m.ResetsAt.Unix()
	}
	return int(max(1, until-now.Unix())), nil
}
