package express

import (
	"context"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func (s *Service) activeSubscription(ctx context.Context, uid int64, now time.Time) (*Entitlement, error) {
	var list []Entitlement
	if err := s.db.WithContext(ctx).Where("uid = ? AND kind = ? AND revoked = ? AND superseded = ?", uid, productSubscription, false, false).
		Order("tier_rank DESC, id DESC").Find(&list).Error; err != nil {
		return nil, err
	}
	for i := range list {
		if list[i].live(now) {
			return &list[i], nil
		}
	}
	return nil, nil
}

func (s *Service) quoteOrder(ctx context.Context, uid int64, product Product, member *Membership, now time.Time) (Quote, *Entitlement, error) {
	level, discount := 0, 0
	if member != nil {
		level, discount = member.Level, member.Discount
	}
	quote := quotePrice(product.PriceCents, level, discount, product.VIPDiscount)
	if product.Kind != productSubscription {
		return quote, nil, nil
	}
	current, err := s.activeSubscription(ctx, uid, now)
	if err != nil || current == nil || product.Rank <= current.Rank {
		return quote, current, err
	}
	paid := current.PaidAmount
	if paid <= 0 && current.OrderID > 0 {
		var old PayOrder
		if s.db.WithContext(ctx).First(&old, current.OrderID).Error == nil {
			paid = old.PayableAmount
		}
	}
	credit := upgradeCredit(paid, current.StartsAt, current.ExpiresAt, now)
	quote = applyUpgradeQuote(quote, credit, current.ID, current.TrafficUsed, current.TotalUsed, product.TrafficBytes, product.ExtraTotal)
	return quote, current, nil
}

func applyUpgradeGrant(tx *gorm.DB, item *Entitlement, from *Entitlement) error {
	if from == nil {
		return nil
	}
	item.TrafficUsed = min(item.TrafficTotal, from.TrafficUsed)
	item.TotalUsed = min(item.ExtraTotal, from.TotalUsed)
	item.DailyUsed = min(item.ExtraDaily, from.DailyUsed)
	item.DailyWindow = from.DailyWindow
	if err := tx.Model(item).Updates(map[string]any{
		"traffic_used": item.TrafficUsed, "total_used": item.TotalUsed, "daily_used": item.DailyUsed, "daily_window": item.DailyWindow,
	}).Error; err != nil {
		return err
	}
	return tx.Model(from).Updates(map[string]any{"superseded": true}).Error
}

func (s *Service) expirePending(ctx context.Context, now time.Time) error {
	return s.db.WithContext(ctx).Model(&PayOrder{}).
		Where("status = ? AND expires_at <= ?", orderPending, now).
		Update("status", orderExpired).Error
}

func (s *Service) lazyExpire(ctx context.Context, order *PayOrder, now time.Time) {
	if order.Status == orderPending && !order.ExpiresAt.After(now) {
		_ = s.db.WithContext(ctx).Unscoped().Model(&PayOrder{}).Where("out_trade_no = ? AND status = ?", order.OutTradeNo, orderPending).
			Update("status", orderExpired).Error
		order.Status = orderExpired
	}
}

func (s *Service) SweepBilling(ctx context.Context) {
	tick := time.NewTicker(30 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-tick.C:
			_ = s.expirePending(context.Background(), now)
		}
	}
}

func lockEntitlement(tx *gorm.DB, id uint64) (Entitlement, error) {
	var item Entitlement
	err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&item, id).Error
	return item, err
}
