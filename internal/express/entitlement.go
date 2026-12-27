package express

import (
	"context"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func (e Entitlement) live(now time.Time) bool {
	if e.Revoked || e.Superseded {
		return false
	}
	if e.ExpiresAt != nil && !e.ExpiresAt.After(now) {
		return false
	}
	return true
}

func (e Entitlement) dailyLeft(now time.Time) int64 {
	if e.ExtraDaily <= 0 {
		return 0
	}
	_, day := windows(now)
	used := e.DailyUsed
	if e.DailyWindow != day {
		used = 0
	}
	return max(0, e.ExtraDaily-used)
}

func (e Entitlement) totalLeft() int64 {
	if e.ExtraTotal <= 0 {
		return 0
	}
	return max(0, e.ExtraTotal-e.TotalUsed)
}

func (e Entitlement) trafficLeft() int64 {
	if e.TrafficTotal <= 0 {
		return 0
	}
	return max(0, e.TrafficTotal-e.TrafficUsed)
}

func (s *Service) entitlementsOn(db *gorm.DB, uid int64) ([]Entitlement, error) {
	var list []Entitlement
	err := db.Where("uid = ? AND revoked = ? AND superseded = ?", uid, false, false).
		Order("CASE WHEN kind = 'subscription' THEN 0 ELSE 1 END, expires_at IS NULL, expires_at, id").
		Find(&list).Error
	return list, err
}

func (s *Service) entitlements(ctx context.Context, uid int64) ([]Entitlement, error) {
	return s.entitlementsOn(s.db.WithContext(ctx), uid)
}

func (s *Service) boostOf(ctx context.Context, uid int64, now time.Time) (BoostView, error) {
	return s.boostOn(s.db.WithContext(ctx), uid, now)
}

func (s *Service) boostOn(db *gorm.DB, uid int64, now time.Time) (BoostView, error) {
	list, err := s.entitlementsOn(db, uid)
	if err != nil {
		return BoostView{}, err
	}
	var n int64
	db.Model(&PayChannel{}).Where("enabled = ?", true).Count(&n)
	view := BoostView{Enabled: n > 0, Items: []Entitlement{}}
	var row BillingRow
	_ = db.First(&row, 1).Error
	settings := BillingSettings{OrderTTLSeconds: row.OrderTTLSeconds, OrderTTLMinutes: row.OrderTTLMinutes, MaxRequestBytes: row.MaxRequestBytes, FreeTrafficBytes: row.FreeTrafficBytes}
	view.FreeTraffic = settings.FreeTrafficBytes
	var trafficLeft int64
	var hasTraffic bool
	for _, item := range list {
		if !item.live(now) {
			continue
		}
		view.Items = append(view.Items, item)
		if item.Kind == productSubscription {
			view.BoostRPM += item.BoostRPM
			view.BoostLinks += item.BoostLinks
			view.BoostCustom += item.BoostCustom
			if item.ExpiresAt != nil && (view.ExpiresAt == nil || item.ExpiresAt.Before(*view.ExpiresAt)) {
				view.ExpiresAt = item.ExpiresAt
			}
		}
		view.RequestRemaining += item.dailyLeft(now) + item.totalLeft()
		if item.TrafficTotal > 0 {
			hasTraffic = true
			trafficLeft += item.trafficLeft()
		}
	}
	var usage TrafficUsage
	_ = db.First(&usage, "uid = ?", uid).Error
	view.TrafficUsed = usage.BytesUsed
	if hasTraffic {
		view.TrafficRemaining = &trafficLeft
	}
	if settings.FreeTrafficBytes > 0 {
		_, day := windows(now)
		used := usage.FreeUsed
		if usage.FreeDay != day {
			used = 0
		}
		left := max(0, settings.FreeTrafficBytes-used)
		view.FreeRemaining = &left
	}
	return view, nil
}

func applyBoost(m *Membership, boost BoostView) *Membership {
	if m == nil {
		return nil
	}
	out := *m
	if out.RPM > 0 && boost.BoostRPM > 0 {
		out.RPM += boost.BoostRPM
	}
	if boost.BoostLinks > 0 {
		out.LinkLimit = min(100, out.LinkLimit+boost.BoostLinks)
	}
	if boost.BoostCustom > 0 {
		out.CustomLimit = min(out.LinkLimit, out.CustomLimit+boost.BoostCustom)
	}
	return &out
}

func (s *Service) consumePaidRequest(ctx context.Context, uid int64, now time.Time) (bool, error) {
	ok := false
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var list []Entitlement
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("uid = ? AND revoked = ? AND superseded = ?", uid, false, false).
			Order("CASE WHEN kind = 'subscription' THEN 0 ELSE 1 END, expires_at IS NULL, expires_at, id").
			Find(&list).Error; err != nil {
			return err
		}
		_, day := windows(now)
		try := func(daily bool) error {
			for i := range list {
				item := &list[i]
				if !item.live(now) {
					continue
				}
				if daily {
					if item.dailyLeft(now) <= 0 {
						continue
					}
					used := item.DailyUsed
					if item.DailyWindow != day {
						used = 0
					}
					item.DailyUsed, item.DailyWindow = used+1, day
				} else {
					if item.totalLeft() <= 0 {
						continue
					}
					item.TotalUsed++
				}
				ok = true
				return tx.Model(item).Updates(map[string]any{
					"daily_used": item.DailyUsed, "daily_window": item.DailyWindow, "total_used": item.TotalUsed,
				}).Error
			}
			return nil
		}
		if err := try(true); err != nil || ok {
			return err
		}
		return try(false)
	})
	return ok, err
}

func (s *Service) trafficAvailable(ctx context.Context, uid int64, now time.Time) (bool, error) {
	settings := s.billingSettings()
	boost, err := s.boostOf(ctx, uid, now)
	if err != nil {
		return false, err
	}
	if settings.FreeTrafficBytes <= 0 && boost.TrafficRemaining == nil {
		return true, nil
	}
	if boost.FreeRemaining != nil && *boost.FreeRemaining > 0 {
		return true, nil
	}
	if boost.TrafficRemaining != nil && *boost.TrafficRemaining > 0 {
		return true, nil
	}
	if settings.FreeTrafficBytes <= 0 && (boost.TrafficRemaining == nil || *boost.TrafficRemaining == 0) && len(boost.Items) == 0 {
		return true, nil
	}
	return false, nil
}

func grantEntitlement(tx *gorm.DB, uid int64, product Product, orderID uint64, now time.Time) error {
	item := Entitlement{
		UID: uid, ProductID: product.ID, OrderID: orderID, Kind: product.Kind, Name: product.Name,
		StartsAt: now, TrafficTotal: product.TrafficBytes, ExtraDaily: product.ExtraDaily, ExtraTotal: product.ExtraTotal,
		BoostRPM: product.BoostRPM, BoostLinks: product.BoostLinks, BoostCustom: product.BoostCustom,
		Rank: product.Rank, PeriodDays: product.ValidityDays,
	}
	if product.ValidityDays > 0 {
		exp := now.Add(time.Duration(product.ValidityDays) * 24 * time.Hour)
		item.ExpiresAt = &exp
	}
	return tx.Create(&item).Error
}
