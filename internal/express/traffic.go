package express

import (
	"context"
	"log"
	"strconv"
	"time"

	"github.com/redis/go-redis/v9"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var deductTraffic = redis.NewScript(`
if redis.call('SETNX', KEYS[2], '1') == 0 then
  return 0
end
redis.call('EXPIRE', KEYS[2], 86400)
local need = tonumber(ARGV[1])
if need <= 0 then
  return 0
end
local freeCap = tonumber(ARGV[2])
local day = ARGV[3]
local freeDay = redis.call('HGET', KEYS[1], 'free_day')
local freeUsed = tonumber(redis.call('HGET', KEYS[1], 'free_used') or '0')
if freeDay ~= day then
  freeUsed = 0
end
local paid = tonumber(redis.call('HGET', KEYS[1], 'paid') or '0')
local leftFree = 0
if freeCap > 0 then
  leftFree = math.max(0, freeCap - freeUsed)
end
if freeCap <= 0 and paid <= 0 and redis.call('HGET', KEYS[1], 'limited') ~= '1' then
  redis.call('HINCRBY', KEYS[1], 'bytes', need)
  return need
end
local available = leftFree + paid
if available <= 0 then
  redis.call('DEL', KEYS[2])
  return -1
end
if available < need then
  need = available
end
local takeFree = math.min(leftFree, need)
local takePaid = need - takeFree
if takeFree > 0 then
  redis.call('HSET', KEYS[1], 'free_day', day)
  redis.call('HINCRBY', KEYS[1], 'free_used', takeFree)
end
if takePaid > 0 then
  redis.call('HINCRBY', KEYS[1], 'paid', -takePaid)
end
redis.call('HINCRBY', KEYS[1], 'bytes', need)
return need
`)

func (s *Service) trafficKey(uid int64) string {
	return s.digest("traffic:" + strconv.FormatInt(uid, 10))
}

func (s *Service) seenKey(id string) string {
	return s.digest("traffic-id:" + id)
}

func (s *Service) loadTrafficCache(ctx context.Context, uid int64, now time.Time) error {
	boost, err := s.boostOf(ctx, uid, now)
	if err != nil {
		return err
	}
	settings := s.billingSettings()
	paid := int64(0)
	limited := "0"
	if boost.TrafficRemaining != nil {
		paid = *boost.TrafficRemaining
		limited = "1"
	}
	if settings.FreeTrafficBytes > 0 {
		limited = "1"
	}
	var usage TrafficUsage
	_ = s.db.WithContext(ctx).First(&usage, "uid = ?", uid).Error
	_, day := windows(now)
	freeUsed := usage.FreeUsed
	if usage.FreeDay != day {
		freeUsed = 0
	}
	return s.cache.HSet(ctx, s.trafficKey(uid), map[string]any{
		"paid": paid, "bytes": usage.BytesUsed, "free_used": freeUsed, "free_day": usage.FreeDay, "limited": limited,
	}).Err()
}

func (s *Service) applyTraffic(ctx context.Context, uid int64, requestID string, nbytes int64, now time.Time) error {
	if uid <= 0 || nbytes < 0 {
		return nil
	}
	if requestID == "" {
		requestID = token(16)
	}
	if err := s.persistTraffic(ctx, uid, requestID, nbytes, now); err != nil {
		_ = s.cache.Del(ctx, s.seenKey(requestID)).Err()
		return err
	}
	if err := s.cache.HGet(ctx, s.trafficKey(uid), "bytes").Err(); err == redis.Nil {
		if err := s.loadTrafficCache(ctx, uid, now); err != nil {
			return err
		}
	}
	settings := s.billingSettings()
	_, day := windows(now)
	n, err := deductTraffic.Run(ctx, s.cache, []string{s.trafficKey(uid), s.seenKey(requestID)}, nbytes, settings.FreeTrafficBytes, strconv.FormatInt(day, 10)).Int64()
	if err != nil {
		return err
	}
	if n < 0 {
		return errTraffic
	}
	return nil
}

func (s *Service) persistTraffic(ctx context.Context, uid int64, requestID string, nbytes int64, now time.Time) error {
	settings := s.billingSettings()
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		rec := TrafficReceipt{RequestID: requestID, UID: uid, Bytes: nbytes}
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&rec).Error; err != nil {
			return err
		}
		if rec.ID == 0 {
			return nil
		}
		_, day := windows(now)
		var usage TrafficUsage
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("uid = ?", uid).First(&usage).Error; err != nil {
			if err != gorm.ErrRecordNotFound {
				return err
			}
			usage = TrafficUsage{UID: uid}
			if err := tx.Create(&usage).Error; err != nil {
				return err
			}
		}
		if usage.FreeDay != day {
			usage.FreeUsed, usage.FreeDay = 0, day
		}
		remain := nbytes
		billed := int64(0)
		limited := settings.FreeTrafficBytes > 0
		if settings.FreeTrafficBytes > 0 {
			take := min(remain, max(0, settings.FreeTrafficBytes-usage.FreeUsed))
			usage.FreeUsed += take
			remain -= take
			billed += take
		}
		var list []Entitlement
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("uid = ? AND revoked = ? AND superseded = ? AND traffic_total > traffic_used", uid, false, false).
			Order("CASE WHEN kind = 'subscription' THEN 0 ELSE 1 END, expires_at IS NULL, expires_at, id").
			Find(&list).Error; err != nil {
			return err
		}
		for i := range list {
			if list[i].TrafficTotal > 0 {
				limited = true
			}
			if remain <= 0 {
				continue
			}
			if !list[i].live(now) {
				continue
			}
			take := min(remain, list[i].trafficLeft())
			if take <= 0 {
				continue
			}
			list[i].TrafficUsed += take
			remain -= take
			billed += take
			if err := tx.Model(&list[i]).Update("traffic_used", list[i].TrafficUsed).Error; err != nil {
				return err
			}
		}
		if !limited {
			billed = nbytes
		}
		usage.BytesUsed += billed
		if billed != nbytes {
			if err := tx.Model(&rec).Update("bytes", billed).Error; err != nil {
				return err
			}
		}
		return tx.Save(&usage).Error
	})
}

func (s *Service) Traffic(ctx context.Context) {
	tick := time.NewTicker(200 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			raw, err := s.cache.RPop(ctx, s.digest("traffic-queue")).Result()
			if err == redis.Nil {
				continue
			}
			if err != nil {
				log.Print("traffic queue unavailable")
				continue
			}
			uid, id, nbytes, ok := parseTrafficJob(raw)
			if !ok {
				continue
			}
			if err := s.applyTraffic(context.Background(), uid, id, nbytes, time.Now()); err != nil && err != errTraffic {
				log.Print("failed to persist gateway traffic")
				_ = s.cache.LPush(context.Background(), s.digest("traffic-queue"), raw).Err()
			}
		}
	}
}

func parseTrafficJob(raw string) (int64, string, int64, bool) {
	var uid, nbytes int64
	var id string
	n, err := fmtSscanf(raw, &uid, &id, &nbytes)
	return uid, id, nbytes, err == nil && n == 3 && uid > 0 && nbytes >= 0 && id != ""
}

func fmtSscanf(raw string, uid *int64, id *string, nbytes *int64) (int, error) {
	parts := split3(raw)
	if len(parts) != 3 {
		return 0, errTraffic
	}
	var err error
	*uid, err = strconv.ParseInt(parts[0], 10, 64)
	if err != nil {
		return 0, err
	}
	*id = parts[1]
	*nbytes, err = strconv.ParseInt(parts[2], 10, 64)
	return 3, err
}

func split3(raw string) []string {
	out := make([]string, 0, 3)
	start := 0
	for i := 0; i < len(raw) && len(out) < 2; i++ {
		if raw[i] == '|' {
			out = append(out, raw[start:i])
			start = i + 1
		}
	}
	out = append(out, raw[start:])
	return out
}

func (s *Service) enqueueTraffic(ctx context.Context, uid int64, requestID string, nbytes int64) error {
	job := strconv.FormatInt(uid, 10) + "|" + requestID + "|" + strconv.FormatInt(nbytes, 10)
	return s.cache.LPush(ctx, s.digest("traffic-queue"), job).Err()
}
