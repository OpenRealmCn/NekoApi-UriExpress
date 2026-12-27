package express

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func (s *Service) provider() PaymentProvider {
	if s.pay != nil {
		return s.pay
	}
	return newEPay()
}

func (s *Service) userBilling(c *gin.Context) {
	v := c.MustGet("session").(session)
	ctx := c.Request.Context()
	var a Account
	if err := s.db.WithContext(ctx).First(&a, "uid = ?", v.UID).Error; err != nil {
		problem(c, err)
		return
	}
	cfg := s.active.Load()
	now := time.Now()
	member := billingMember(a, cfg.Config, now)
	boost, err := s.boostOf(ctx, v.UID, now)
	if err != nil {
		problem(c, err)
		return
	}
	var products []Product
	if err := s.db.WithContext(ctx).Where("enabled = ?", true).Order("sort, id").Find(&products).Error; err != nil {
		problem(c, err)
		return
	}
	var channels []PayChannel
	if err := s.db.WithContext(ctx).Where("enabled = ?", true).Order("sort, id").Find(&channels).Error; err != nil {
		problem(c, err)
		return
	}
	type offer struct {
		Product
		Quote
	}
	offers := make([]offer, 0, len(products))
	for _, p := range products {
		quote, _, err := s.quoteOrder(ctx, v.UID, p, member, now)
		if err != nil {
			problem(c, err)
			return
		}
		if !v.CanRead {
			quote.VIPLevel = 0
		}
		offers = append(offers, offer{Product: p, Quote: quote})
	}
	publicChannels := make([]PayChannel, 0, len(channels))
	for _, ch := range channels {
		publicChannels = append(publicChannels, maskChannel(ch))
	}
	var visible *Membership
	if v.CanRead {
		visible = applyBoost(member, boost)
	}
	c.JSON(200, gin.H{
		"enabled": s.billingEnabled(), "products": offers, "channels": publicChannels,
		"boost": boost, "membership": visible,
	})
}

func (s *Service) createOrder(c *gin.Context) {
	v := c.MustGet("session").(session)
	if v.UID <= 0 {
		fail(c, 401, "请重新登录")
		return
	}
	var in struct {
		ProductID uint64 `json:"product_id"`
		ChannelID uint64 `json:"channel_id"`
		Amount    *int64 `json:"amount"`
		Price     *int64 `json:"price"`
	}
	dec := json.NewDecoder(c.Request.Body)
	dec.DisallowUnknownFields()
	if dec.Decode(&in) != nil || dec.Decode(&struct{}{}) != io.EOF || in.ProductID == 0 || in.ChannelID == 0 {
		fail(c, 400, "请选择商品和支付通道。")
		return
	}
	if !s.billingEnabled() {
		fail(c, 409, errPayDisabled.Error())
		return
	}
	ctx := c.Request.Context()
	limited, err := s.over(ctx, "order:"+strconv.FormatInt(v.UID, 10), 20)
	if err != nil {
		problem(c, err)
		return
	}
	if limited {
		fail(c, 429, "下单过于频繁，请稍后再试。")
		return
	}
	var product Product
	if err := s.db.WithContext(ctx).First(&product, in.ProductID).Error; err != nil || !product.Enabled {
		fail(c, 404, errPayProduct.Error())
		return
	}
	var channel PayChannel
	if err := s.db.WithContext(ctx).First(&channel, in.ChannelID).Error; err != nil || !channel.Enabled {
		fail(c, 404, errPayChannel.Error())
		return
	}
	var a Account
	if err := s.db.WithContext(ctx).First(&a, "uid = ?", v.UID).Error; err != nil {
		problem(c, err)
		return
	}
	if a.Blocked {
		problem(c, errBlocked)
		return
	}
	cfg := s.active.Load()
	now := time.Now()
	member := billingMember(a, cfg.Config, now)
	quote, _, err := s.quoteOrder(ctx, v.UID, product, member, now)
	if err != nil {
		problem(c, err)
		return
	}
	order := PayOrder{
		OutTradeNo: "UX" + now.UTC().Format("20060102150405") + token(8),
		UID:        v.UID, ProductID: product.ID, ChannelID: channel.ID, Status: orderPending,
		OriginalAmount: quote.OriginalAmount, VIPLevel: quote.VIPLevel, DiscountRate: quote.DiscountRate,
		VIPDiscountRate: quote.VIPDiscountRate, UpgradeCredit: quote.UpgradeCredit, FromEntitlementID: quote.FromEntitlementID,
		PayableAmount: quote.PayableAmount, Currency: product.Currency, ProductName: product.Name,
		ProductKind: product.Kind, Snapshot: snapshotProduct(product),
		ExpiresAt: now.Add(s.orderTTL(channel)),
	}
	if err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if quote.FromEntitlementID > 0 {
			from, err := lockEntitlement(tx, quote.FromEntitlementID)
			if err != nil {
				return err
			}
			if from.UID != v.UID || from.Superseded || from.Revoked || !from.live(now) {
				return errPayProduct
			}
			var pending int64
			if err := tx.Model(&PayOrder{}).
				Where("from_entitlement_id = ? AND status IN ?", quote.FromEntitlementID, []string{orderPending, orderPaid}).
				Count(&pending).Error; err != nil {
				return err
			}
			if pending > 0 {
				return errUpgradeBusy
			}
		}
		return tx.Create(&order).Error
	}); err != nil {
		if errors.Is(err, errUpgradeBusy) {
			fail(c, 409, err.Error())
			return
		}
		problem(c, err)
		return
	}
	if order.PayableAmount == 0 {
		if err := s.fulfillOrder(ctx, order.OutTradeNo, "upgrade-credit", 0); err != nil {
			problem(c, err)
			return
		}
		_ = s.db.WithContext(ctx).Where("out_trade_no = ?", order.OutTradeNo).First(&order).Error
		c.JSON(200, gin.H{"order": order, "pay_url": "", "quote": quote, "fulfilled": true})
		return
	}
	notify := strings.TrimRight(cfg.PublicURL, "/") + "/api/pay/notify"
	ret := strings.TrimRight(cfg.PublicURL, "/") + "/api/pay/return"
	payURL, err := s.provider().CheckoutURL(ctx, channel, order, notify, ret, cfg.clientIP(c))
	if err != nil {
		log.Printf("checkout failed for order %s: %v", order.OutTradeNo, err)
		if failErr := s.db.WithContext(ctx).Model(&PayOrder{}).Where("id = ? AND status = ?", order.ID, orderPending).Update("status", orderFailed).Error; failErr != nil {
			log.Printf("failed to mark order %s as failed: %v", order.OutTradeNo, failErr)
		}
		fail(c, 503, "服务暂时不可用，请稍后重试")
		return
	}
	c.JSON(200, gin.H{"order": order, "pay_url": payURL, "quote": quote})
}

func (s *Service) userOrders(c *gin.Context) {
	v := c.MustGet("session").(session)
	var list []PayOrder
	var total int64
	q := s.db.WithContext(c.Request.Context()).Model(&PayOrder{}).Where("uid = ?", v.UID)
	if err := q.Count(&total).Order("id DESC").Offset(page(c)).Limit(20).Find(&list).Error; err != nil {
		problem(c, err)
		return
	}
	c.JSON(200, gin.H{"total": total, "items": list})
}

func (s *Service) userOrder(c *gin.Context) {
	v := c.MustGet("session").(session)
	var order PayOrder
	if err := s.db.WithContext(c.Request.Context()).Where("out_trade_no = ? AND uid = ?", c.Param("no"), v.UID).First(&order).Error; err != nil {
		fail(c, 404, errPayOrder.Error())
		return
	}
	s.lazyExpire(c.Request.Context(), &order, time.Now())
	if order.Status == orderPending || order.Status == orderExpired {
		_ = s.reconcileOrder(c.Request.Context(), order.OutTradeNo)
		_ = s.db.WithContext(c.Request.Context()).Where("out_trade_no = ?", order.OutTradeNo).First(&order).Error
	}
	c.JSON(200, order)
}

func (s *Service) payNotify(c *gin.Context) {
	values := notifyValues(c.Request)
	outTradeNo := values.Get("out_trade_no")
	if outTradeNo == "" {
		c.String(400, "fail")
		return
	}
	if err := s.fulfillNotify(c, values); err != nil {
		c.String(400, "fail")
		return
	}
	c.String(200, "success")
}

func (s *Service) payReturn(c *gin.Context) {
	values := notifyValues(c.Request)
	outTradeNo := values.Get("out_trade_no")
	if outTradeNo != "" {
		_ = s.reconcileOrder(c.Request.Context(), outTradeNo)
	}
	target := "/dashboard"
	if outTradeNo != "" {
		target += "?order=" + outTradeNo
	}
	c.Redirect(http.StatusFound, target)
}

func (s *Service) fulfillNotify(c *gin.Context, values url.Values) error {
	var order PayOrder
	if err := s.db.WithContext(c.Request.Context()).Unscoped().Where("out_trade_no = ?", values.Get("out_trade_no")).First(&order).Error; err != nil {
		return errPayOrder
	}
	var channel PayChannel
	if err := s.db.WithContext(c.Request.Context()).Unscoped().First(&channel, order.ChannelID).Error; err != nil {
		return errPayChannel
	}
	if err := s.provider().VerifyNotify(channel, values); err != nil {
		return err
	}
	cents, err := parseYuan(values.Get("money"))
	if err != nil || cents != order.PayableAmount {
		return errPayAmount
	}
	paid, tradeNo, amount, err := s.provider().QueryPaid(c.Request.Context(), channel, order.OutTradeNo)
	if err == nil {
		if !paid {
			return errors.New("provider has not confirmed payment")
		}
		if amount != order.PayableAmount {
			return errPayAmount
		}
		if tradeNo != "" {
			values.Set("trade_no", tradeNo)
		}
	}
	return s.fulfillOrder(c.Request.Context(), order.OutTradeNo, values.Get("trade_no"), order.PayableAmount)
}

func (s *Service) reconcileOrder(ctx context.Context, outTradeNo string) error {
	var order PayOrder
	if err := s.db.WithContext(ctx).Unscoped().Where("out_trade_no = ?", outTradeNo).First(&order).Error; err != nil {
		return err
	}
	if order.Status == orderFulfilled {
		return nil
	}
	s.lazyExpire(ctx, &order, time.Now())
	var channel PayChannel
	if err := s.db.WithContext(ctx).Unscoped().First(&channel, order.ChannelID).Error; err != nil {
		return err
	}
	paid, tradeNo, amount, err := s.provider().QueryPaid(ctx, channel, outTradeNo)
	if err != nil {
		return err
	}
	if !paid {
		return errors.New("provider has not confirmed payment")
	}
	if amount != order.PayableAmount {
		return errPayAmount
	}
	return s.fulfillOrder(ctx, outTradeNo, tradeNo, order.PayableAmount)
}

func (s *Service) fulfillOrder(ctx context.Context, outTradeNo, tradeNo string, paidCents int64) error {
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var order PayOrder
		if err := tx.Unscoped().Clauses(clause.Locking{Strength: "UPDATE"}).Where("out_trade_no = ?", outTradeNo).First(&order).Error; err != nil {
			return err
		}
		if order.Status == orderFulfilled {
			return nil
		}
		if order.Status != orderPending && order.Status != orderPaid && order.Status != orderExpired && order.Status != orderFailed {
			return errors.New("order is not payable")
		}
		if paidCents != order.PayableAmount {
			return errPayAmount
		}
		now := time.Now()
		if order.Status != orderPaid {
			order.Status, order.PaidAt = orderPaid, &now
			order.ProviderTradeNo = tradeNo
			if err := tx.Unscoped().Model(&order).Updates(map[string]any{"status": orderPaid, "paid_at": now, "provider_trade_no": tradeNo}).Error; err != nil {
				return err
			}
		}
		var existing int64
		if err := tx.Model(&Entitlement{}).Where("order_id = ?", order.ID).Count(&existing).Error; err != nil {
			return err
		}
		fallback := false
		if existing == 0 {
			product := parseSnapshot(order.Snapshot)
			if product.ID == 0 {
				if err := tx.First(&product, order.ProductID).Error; err != nil {
					return err
				}
			}
			if err := grantEntitlement(tx, order.UID, product, order.ID, now); err != nil {
				return err
			}
			var granted Entitlement
			if err := tx.Where("order_id = ?", order.ID).First(&granted).Error; err != nil {
				return err
			}
			paidAmount := order.PayableAmount + order.UpgradeCredit
			if order.FromEntitlementID > 0 {
				from, err := lockEntitlement(tx, order.FromEntitlementID)
				if err != nil {
					return err
				}
				if from.UID != order.UID {
					return errors.New("upgrade source is no longer valid")
				}
				if from.Superseded || from.Revoked || !from.live(now) {
					// A late payment after the source was already consumed still grants
					// the purchased product, without applying the upgrade deduction again.
					fallback = true
					paidAmount = order.PayableAmount
				} else if err := applyUpgradeGrant(tx, &granted, &from); err != nil {
					return err
				}
			}
			if err := tx.Model(&granted).Update("paid_amount", paidAmount).Error; err != nil {
				return err
			}
		}
		return tx.Unscoped().Model(&order).Updates(map[string]any{
			"status": orderFulfilled, "fulfilled_at": now, "provider_trade_no": tradeNo, "upgrade_fallback": fallback,
		}).Error
	})
	if err != nil {
		return err
	}
	var order PayOrder
	if s.db.WithContext(ctx).Unscoped().Where("out_trade_no = ?", outTradeNo).First(&order).Error == nil {
		_ = s.cache.Del(ctx, s.trafficKey(order.UID)).Err()
	}
	return nil
}

func (s *Service) adminProducts(c *gin.Context) {
	var list []Product
	if err := s.db.WithContext(c.Request.Context()).Order("sort, id").Find(&list).Error; err != nil {
		problem(c, err)
		return
	}
	c.JSON(200, gin.H{"items": list})
}

func (s *Service) saveProduct(c *gin.Context) {
	var in Product
	raw, err := io.ReadAll(c.Request.Body)
	if err != nil || json.Unmarshal(raw, &in) != nil {
		fail(c, 400, "商品格式错误")
		return
	}
	if in.ID == 0 && !bytes.Contains(raw, []byte(`"enabled"`)) {
		in.Enabled = true
	}
	if !bytes.Contains(raw, []byte(`"vip_discount"`)) {
		in.VIPDiscount = true
	}
	if in.Currency == "" {
		in.Currency = "CNY"
	}
	if err := in.validate(); err != nil {
		fail(c, 400, err.Error())
		return
	}
	in.Name, in.Description, in.Badge = strings.TrimSpace(in.Name), strings.TrimSpace(in.Description), strings.TrimSpace(in.Badge)
	in.Currency = strings.ToUpper(strings.TrimSpace(in.Currency))
	ctx := c.Request.Context()
	actor := c.MustGet("session").(session).UID
	if in.ID == 0 {
		if err := s.db.WithContext(ctx).Create(&in).Error; err != nil {
			problem(c, err)
			return
		}
	} else {
		if err := s.db.WithContext(ctx).Model(&Product{}).Where("id = ?", in.ID).Select(
			"kind", "name", "description", "badge", "highlight", "enabled", "sort", "price_cents", "currency",
			"validity_days", "traffic_bytes", "extra_daily", "extra_total", "boost_rpm", "boost_links", "boost_custom", "vip_discount", "tier_rank",
		).Updates(in).Error; err != nil {
			problem(c, err)
			return
		}
	}
	_ = s.db.Create(&Event{ActorID: actor, Action: "billing_product", Status: 200, Resource: in.Name}).Error
	s.adminProducts(c)
}

func (s *Service) adminChannels(c *gin.Context) {
	var list []PayChannel
	if err := s.db.WithContext(c.Request.Context()).Order("sort, id").Find(&list).Error; err != nil {
		problem(c, err)
		return
	}
	out := make([]PayChannel, 0, len(list))
	for _, ch := range list {
		out = append(out, maskChannel(ch))
	}
	c.JSON(200, gin.H{"items": out})
}

func (s *Service) saveChannel(c *gin.Context) {
	var in PayChannel
	if c.ShouldBindJSON(&in) != nil {
		fail(c, 400, "通道格式错误")
		return
	}
	in.APIBase = strings.TrimRight(strings.TrimSpace(in.APIBase), "/")
	requireSecret := in.ID == 0 || strings.TrimSpace(in.Secret) != ""
	if err := in.validate(requireSecret); err != nil {
		fail(c, 400, err.Error())
		return
	}
	ctx := c.Request.Context()
	actor := c.MustGet("session").(session).UID
	if in.ID == 0 {
		if err := s.db.WithContext(ctx).Create(&in).Error; err != nil {
			problem(c, err)
			return
		}
	} else {
		var current PayChannel
		if err := s.db.WithContext(ctx).First(&current, in.ID).Error; err != nil {
			problem(c, err)
			return
		}
		fields := []string{"name", "api_base", "p_id", "method", "icon", "label", "enabled", "sort", "timeout_minutes", "checkout_mode"}
		if strings.TrimSpace(in.Secret) != "" {
			fields = append(fields, "secret")
		}
		if err := s.db.WithContext(ctx).Model(&current).Select(fields).Updates(in).Error; err != nil {
			problem(c, err)
			return
		}
	}
	_ = s.db.Create(&Event{ActorID: actor, Action: "billing_channel", Status: 200, Resource: in.Name}).Error
	s.adminChannels(c)
}

func (s *Service) deleteProduct(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || id == 0 {
		fail(c, 400, "请选择要删除的商品")
		return
	}
	ctx := c.Request.Context()
	var product Product
	if err := s.db.WithContext(ctx).First(&product, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			fail(c, 404, errPayProduct.Error())
			return
		}
		problem(c, err)
		return
	}
	if err := s.db.WithContext(ctx).Delete(&Product{}, id).Error; err != nil {
		problem(c, err)
		return
	}
	actor := c.MustGet("session").(session).UID
	_ = s.db.Create(&Event{ActorID: actor, Action: "billing_product_delete", Status: 200, Resource: product.Name}).Error
	s.adminProducts(c)
}

func (s *Service) deleteChannel(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || id == 0 {
		fail(c, 400, "请选择要删除的支付方式")
		return
	}
	ctx := c.Request.Context()
	var channel PayChannel
	if err := s.db.WithContext(ctx).First(&channel, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			fail(c, 404, errPayChannel.Error())
			return
		}
		problem(c, err)
		return
	}
	if err := s.db.WithContext(ctx).Delete(&channel).Error; err != nil {
		problem(c, err)
		return
	}
	actor := c.MustGet("session").(session).UID
	_ = s.db.Create(&Event{ActorID: actor, Action: "billing_channel_delete", Status: 200, Resource: channel.Name}).Error
	s.adminChannels(c)
}

func (s *Service) adminOrders(c *gin.Context) {
	var list []PayOrder
	var total int64
	q := s.db.WithContext(c.Request.Context()).Model(&PayOrder{})
	if uid := strings.TrimSpace(c.Query("uid")); uid != "" {
		q = q.Where("uid = ?", uid)
	}
	if status := strings.TrimSpace(c.Query("status")); status != "" {
		q = q.Where("status = ?", status)
	}
	if err := q.Count(&total).Order("id DESC").Offset(page(c)).Limit(20).Find(&list).Error; err != nil {
		problem(c, err)
		return
	}
	c.JSON(200, gin.H{"total": total, "items": list})
}

func (s *Service) adminReconcile(c *gin.Context) {
	var in struct {
		OutTradeNo string `json:"out_trade_no"`
	}
	if c.ShouldBindJSON(&in) != nil || strings.TrimSpace(in.OutTradeNo) == "" {
		fail(c, 400, "请提供订单号")
		return
	}
	if err := s.reconcileOrder(c.Request.Context(), in.OutTradeNo); err != nil {
		fail(c, 409, "尚未确认支付，请稍后重试。")
		return
	}
	var order PayOrder
	_ = s.db.Unscoped().Where("out_trade_no = ?", in.OutTradeNo).First(&order).Error
	c.JSON(200, order)
}

func (s *Service) manualFulfill(c *gin.Context) {
	outTradeNo := strings.TrimSpace(c.Param("out_trade_no"))
	if outTradeNo == "" {
		fail(c, 400, "请提供订单号")
		return
	}
	var in struct {
		TradeNo string `json:"trade_no"`
		Note    string `json:"note"`
	}
	raw, err := io.ReadAll(c.Request.Body)
	if err != nil {
		fail(c, 400, "补单参数错误")
		return
	}
	if len(bytes.TrimSpace(raw)) > 0 && json.Unmarshal(raw, &in) != nil {
		fail(c, 400, "补单参数错误")
		return
	}
	actor := c.MustGet("session").(session).UID
	tradeNo := strings.TrimSpace(in.TradeNo)
	if tradeNo == "" {
		tradeNo = strings.TrimSpace(in.Note)
	}
	if tradeNo == "" {
		tradeNo = "manual:" + strconv.FormatInt(actor, 10)
	}
	if len(tradeNo) > 64 {
		fail(c, 400, "支付单号最多 64 字")
		return
	}
	var order PayOrder
	if err := s.db.WithContext(c.Request.Context()).Unscoped().Where("out_trade_no = ?", outTradeNo).First(&order).Error; err != nil {
		fail(c, 404, errPayOrder.Error())
		return
	}
	if order.Status == orderFulfilled {
		fail(c, 409, "该订单已完成发放，无需重复补单")
		return
	}
	if err := s.fulfillOrder(c.Request.Context(), outTradeNo, tradeNo, order.PayableAmount); err != nil {
		fail(c, 409, "无法完成补单，请稍后重试。")
		return
	}
	_ = s.db.Create(&Event{UID: order.UID, ActorID: actor, Action: "billing_order_manual_fulfill", Status: 200, Resource: outTradeNo, Detail: tradeNo}).Error
	_ = s.db.Unscoped().Where("out_trade_no = ?", outTradeNo).First(&order).Error
	c.JSON(200, order)
}

func (s *Service) deleteOrder(c *gin.Context) {
	outTradeNo := strings.TrimSpace(c.Param("out_trade_no"))
	if outTradeNo == "" {
		fail(c, 400, "请提供订单号")
		return
	}
	ctx := c.Request.Context()
	var order PayOrder
	if err := s.db.WithContext(ctx).Where("out_trade_no = ?", outTradeNo).First(&order).Error; err != nil {
		fail(c, 404, errPayOrder.Error())
		return
	}
	if order.Status == orderPending {
		fail(c, 409, "待支付订单不可删除，请等待超时或确认状态后再操作")
		return
	}
	if err := s.db.WithContext(ctx).Delete(&order).Error; err != nil {
		problem(c, err)
		return
	}
	actor := c.MustGet("session").(session).UID
	_ = s.db.Create(&Event{UID: order.UID, ActorID: actor, Action: "billing_order_delete", Status: 200, Resource: outTradeNo}).Error
	c.JSON(200, gin.H{"deleted": true, "out_trade_no": outTradeNo})
}

func (s *Service) adminBillingSettings(c *gin.Context) {
	c.JSON(200, s.billingSettings())
}

func (s *Service) saveBillingSettings(c *gin.Context) {
	var in BillingSettings
	if c.ShouldBindJSON(&in) != nil {
		fail(c, 400, "请检查订单超时分钟数、单请求体积和免费流量设置。")
		return
	}
	if in.OrderTTLMinutes == 0 && in.OrderTTLSeconds >= 60 {
		in.OrderTTLMinutes = in.OrderTTLSeconds / 60
	}
	if in.OrderTTLMinutes < 1 || in.OrderTTLMinutes > 10080 || in.MaxRequestBytes < 0 || in.FreeTrafficBytes < 0 {
		fail(c, 400, "请检查订单超时分钟数、单请求体积和免费流量设置。")
		return
	}
	if err := s.db.WithContext(c.Request.Context()).Model(&BillingRow{}).Where("id = 1").Updates(map[string]any{
		"order_ttl_minutes": in.OrderTTLMinutes, "order_ttl_seconds": in.OrderTTLMinutes * 60, "max_request_bytes": in.MaxRequestBytes, "free_traffic_bytes": in.FreeTrafficBytes,
	}).Error; err != nil {
		problem(c, err)
		return
	}
	c.JSON(200, s.billingSettings())
}

func (s *Service) adminEntitlements(c *gin.Context) {
	uid, err := strconv.ParseInt(c.Query("uid"), 10, 64)
	if err != nil || uid <= 0 {
		fail(c, 400, "请提供账户 ID")
		return
	}
	boost, err := s.boostOf(c.Request.Context(), uid, time.Now())
	if err != nil {
		problem(c, err)
		return
	}
	c.JSON(200, boost)
}

func (s *Service) adjustEntitlement(c *gin.Context) {
	var in struct {
		UID          int64  `json:"uid"`
		ProductID    uint64 `json:"product_id"`
		Entitlement  uint64 `json:"entitlement_id"`
		Action       string `json:"action"`
		TrafficBytes int64  `json:"traffic_bytes"`
		ExtraDaily   int64  `json:"extra_daily"`
		ExtraTotal   int64  `json:"extra_total"`
		Days         int    `json:"days"`
	}
	if c.ShouldBindJSON(&in) != nil || in.UID <= 0 {
		fail(c, 400, "请提供账户和调整内容")
		return
	}
	ctx := c.Request.Context()
	actor := c.MustGet("session").(session).UID
	now := time.Now()
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		switch in.Action {
		case "grant":
			var product Product
			if in.ProductID > 0 {
				if err := tx.First(&product, in.ProductID).Error; err != nil {
					return errPayProduct
				}
			} else {
				product = Product{Kind: productPack, Name: "手动加量", TrafficBytes: in.TrafficBytes, ExtraDaily: in.ExtraDaily, ExtraTotal: in.ExtraTotal, ValidityDays: in.Days, VIPDiscount: true}
				if product.TrafficBytes == 0 && product.ExtraDaily == 0 && product.ExtraTotal == 0 {
					return errors.New("请填写要发放的额度")
				}
			}
			if err := grantEntitlement(tx, in.UID, product, 0, now); err != nil {
				return err
			}
		case "revoke":
			if in.Entitlement == 0 {
				return errors.New("请选择要撤销的权益")
			}
			return tx.Model(&Entitlement{}).Where("id = ? AND uid = ?", in.Entitlement, in.UID).Update("revoked", true).Error
		case "adjust":
			if in.Entitlement == 0 {
				return errors.New("请选择要调整的权益")
			}
			var item Entitlement
			if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ? AND uid = ?", in.Entitlement, in.UID).First(&item).Error; err != nil {
				return err
			}
			if in.TrafficBytes != 0 {
				item.TrafficTotal = max(item.TrafficUsed, item.TrafficTotal+in.TrafficBytes)
			}
			if in.ExtraTotal != 0 {
				item.ExtraTotal = max(item.TotalUsed, item.ExtraTotal+in.ExtraTotal)
			}
			if in.ExtraDaily != 0 {
				item.ExtraDaily = max(0, item.ExtraDaily+in.ExtraDaily)
			}
			if in.Days != 0 {
				base := now
				if item.ExpiresAt != nil && item.ExpiresAt.After(now) {
					base = *item.ExpiresAt
				}
				exp := base.Add(time.Duration(in.Days) * 24 * time.Hour)
				item.ExpiresAt = &exp
			}
			return tx.Save(&item).Error
		default:
			return errors.New("无效操作")
		}
		return tx.Create(&Event{UID: in.UID, ActorID: actor, Action: "billing_" + in.Action, Status: 200}).Error
	})
	if err != nil {
		fail(c, 400, err.Error())
		return
	}
	_ = s.cache.Del(ctx, s.trafficKey(in.UID)).Err()
	boost, err := s.boostOf(ctx, in.UID, now)
	if err != nil {
		problem(c, err)
		return
	}
	c.JSON(200, boost)
}

func (s *Service) reportTraffic(c *gin.Context) {
	if subtleCompare(c.GetHeader("X-Gateway-Secret"), s.gateway) {
		c.Status(403)
		return
	}
	if c.GetHeader("X-Traffic-Bill") != "1" {
		c.Status(204)
		return
	}
	uid, _ := strconv.ParseInt(c.GetHeader("X-Traffic-UID"), 10, 64)
	reqLen, _ := strconv.ParseInt(c.GetHeader("X-Traffic-Request"), 10, 64)
	sent, _ := strconv.ParseInt(c.GetHeader("X-Traffic-Sent"), 10, 64)
	id := strings.TrimSpace(c.GetHeader("X-Traffic-ID"))
	if uid <= 0 || reqLen < 0 || sent < 0 {
		c.Status(204)
		return
	}
	if err := s.enqueueTraffic(c.Request.Context(), uid, id, reqLen+sent); err != nil {
		if applyErr := s.applyTraffic(c.Request.Context(), uid, id, reqLen+sent, time.Now()); applyErr != nil && applyErr != errTraffic {
			c.Status(503)
			return
		}
	}
	c.Status(204)
}

func subtleCompare(got, want string) bool {
	return subtle.ConstantTimeCompare([]byte(got), []byte(want)) != 1
}
