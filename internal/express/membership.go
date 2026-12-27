package express

import (
	"context"
	"database/sql"
	"time"
)

type Tier struct {
	Minimum     int64 `yaml:"minimum_usage" json:"minimum"`
	RPM         int   `yaml:"requests_per_minute" json:"rpm"`
	Daily       int64 `yaml:"daily_request_limit" json:"daily_limit"`
	LinkLimit   int   `yaml:"link_limit" json:"link_limit"`
	CustomLimit int   `yaml:"custom_limit" json:"custom_limit"`
	Discount    int   `yaml:"discount" json:"discount,omitempty"` // percent off paid boosts; 0 = full price
}

func (c Config) tiers() []Tier {
	tiers := append([]Tier{{Minimum: c.Minimum, RPM: c.RPM, Daily: c.DailyLimit, LinkLimit: c.LinkLimit, CustomLimit: c.CustomLimit, Discount: c.Discount}}, c.HigherTiers...)
	for i := range tiers {
		// Existing settings rows and deployment files predate multi-link accounts.
		if tiers[i].LinkLimit == 0 {
			tiers[i].LinkLimit = 1
		}
	}
	return tiers
}

type ForwardRule struct {
	Path    string `yaml:"path" json:"path"`
	Enabled bool   `yaml:"enabled" json:"enabled"`
	RPM     int    `yaml:"rpm" json:"rpm"`
	Daily   int64  `yaml:"daily_limit" json:"daily_limit"`
}

type PathUsage struct {
	ForwardRule
	MinuteUsed int64 `json:"minute_used"`
	DailyUsed  int64 `json:"daily_used"`
}

func (c Config) rules() []ForwardRule {
	rules := []ForwardRule{{Path: "/v1", Enabled: c.Forwarding == nil}, {Path: "/v2"}, {Path: "/api"}}
	for i := range rules {
		for _, configured := range c.Forwarding {
			if configured.Path == rules[i].Path {
				rules[i] = configured
			}
		}
	}
	return rules
}

func (c Config) defaultPath() string {
	for _, rule := range c.rules() {
		if rule.Enabled {
			return rule.Path
		}
	}
	return ""
}

func (c Config) enabledRule(path string) (ForwardRule, bool) {
	for _, rule := range c.rules() {
		if rule.Path == path && rule.Enabled {
			return rule, true
		}
	}
	return ForwardRule{}, false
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
func (s *Service) consume(ctx context.Context, a Account, m *Membership, now time.Time, rule ForwardRule) (int, error) {
	minute, day := windows(now)
	result := s.db.WithContext(ctx).Exec(`UPDATE accounts SET
		minute_count = CASE WHEN minute_window = @minute THEN minute_count + 1 ELSE 1 END,
		day_count = CASE WHEN day_window = @day THEN day_count + 1 ELSE 1 END,
		v1_minute = CASE WHEN minute_window = @minute THEN v1_minute ELSE 0 END + @v1,
		v2_minute = CASE WHEN minute_window = @minute THEN v2_minute ELSE 0 END + @v2,
		api_minute = CASE WHEN minute_window = @minute THEN api_minute ELSE 0 END + @api,
		v1_day = CASE WHEN day_window = @day THEN v1_day ELSE 0 END + @v1,
		v2_day = CASE WHEN day_window = @day THEN v2_day ELSE 0 END + @v2,
		api_day = CASE WHEN day_window = @day THEN api_day ELSE 0 END + @api,
		minute_window = @minute, day_window = @day
		WHERE uid = @uid AND route = @route AND blocked = 0 AND policy_version = @version
		AND minute_window <= @minute AND day_window <= @day
		AND (@rpm = 0 OR minute_window < @minute OR minute_count < @rpm)
		AND (@daily = 0 OR day_window < @day OR day_count < @daily)
		AND (@pathRPM = 0 OR minute_window < @minute OR
			CASE @path WHEN '/v1' THEN v1_minute WHEN '/v2' THEN v2_minute ELSE api_minute END < @pathRPM)
		AND (@pathDaily = 0 OR day_window < @day OR
			CASE @path WHEN '/v1' THEN v1_day WHEN '/v2' THEN v2_day ELSE api_day END < @pathDaily)`,
		sql.Named("minute", minute), sql.Named("day", day), sql.Named("uid", a.UID),
		sql.Named("route", *a.Route), sql.Named("version", a.PolicyVersion),
		sql.Named("rpm", m.RPM), sql.Named("daily", m.Daily),
		sql.Named("path", rule.Path), sql.Named("pathRPM", rule.RPM), sql.Named("pathDaily", rule.Daily),
		sql.Named("v1", rule.Path == "/v1"), sql.Named("v2", rule.Path == "/v2"), sql.Named("api", rule.Path == "/api"))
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
	_, pathCount := current.pathCounts(rule.Path, now)
	if (m.Daily > 0 && current.DayWindow == day && current.DayCount >= m.Daily) || (rule.Daily > 0 && pathCount >= rule.Daily) {
		until = m.ResetsAt.Unix()
	}
	return int(max(1, until-now.Unix())), nil
}

func (a Account) pathCounts(path string, now time.Time) (int64, int64) {
	minute, day := windows(now)
	var perMinute, perDay int64
	switch path {
	case "/v1":
		perMinute, perDay = a.V1Minute, a.V1Day
	case "/v2":
		perMinute, perDay = a.V2Minute, a.V2Day
	case "/api":
		perMinute, perDay = a.APIMinute, a.APIDay
	}
	if minute != a.MinuteWindow {
		perMinute = 0
	}
	if day != a.DayWindow {
		perDay = 0
	}
	return perMinute, perDay
}
