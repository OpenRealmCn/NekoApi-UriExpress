package express

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestPublicTierOmitsZeroDiscount(t *testing.T) {
	s, h := fixture(t)
	req := httptest.NewRequest(http.MethodGet, "/api/config", nil)
	out := httptest.NewRecorder()
	h.ServeHTTP(out, req)
	if out.Code != 200 {
		t.Fatalf("config: %d", out.Code)
	}
	var public struct {
		Tiers []map[string]any `json:"tiers"`
	}
	if err := json.Unmarshal(out.Body.Bytes(), &public); err != nil || len(public.Tiers) == 0 {
		t.Fatal(err)
	}
	if _, ok := public.Tiers[0]["discount"]; ok {
		t.Fatalf("zero discount must keep the old public tier shape: %s", out.Body)
	}
	cfg := s.cfg
	cfg.Discount = 10
	s.activate(cfg, SettingsRow{Revision: 1})
	out = httptest.NewRecorder()
	h.ServeHTTP(out, req)
	if err := json.Unmarshal(out.Body.Bytes(), &public); err != nil {
		t.Fatal(err)
	}
	if public.Tiers[0]["discount"] != float64(10) {
		t.Fatalf("nonzero discount missing: %s", out.Body)
	}
}

func TestDisabledProductAndChannelPersist(t *testing.T) {
	s, h := fixture(t)
	admin := postJSON(t, h, "/api/admin/login", map[string]string{"username": "admin", "password": "password-test"}, nil, 204).Result().Cookies()[0]
	postJSON(t, h, "/api/admin/billing/products", map[string]any{
		"kind": "pack", "name": "下架包", "enabled": false, "price_cents": 100, "currency": "CNY",
		"traffic_bytes": 1024, "vip_discount": false,
	}, admin, 200)
	var product Product
	if err := s.db.Where("name = ?", "下架包").First(&product).Error; err != nil || product.Enabled || product.VIPDiscount {
		t.Fatalf("false product flags were not persisted: %+v %v", product, err)
	}
	postJSON(t, h, "/api/admin/billing/channels", map[string]any{
		"name": "停用通道", "api_base": "http://127.0.0.1:18081", "pid": "1001", "secret": "k", "method": "alipay", "enabled": false,
	}, admin, 200)
	var channel PayChannel
	if err := s.db.Where("name = ?", "停用通道").First(&channel).Error; err != nil || channel.Enabled {
		t.Fatalf("disabled channel was saved as enabled: %+v %v", channel, err)
	}
	postJSON(t, h, "/api/admin/billing/products", map[string]any{
		"id": product.ID, "kind": "pack", "name": "下架包", "enabled": false, "price_cents": 100, "currency": "CNY",
		"traffic_bytes": 1024, "vip_discount": false,
	}, admin, 200)
	if err := s.db.First(&product, product.ID).Error; err != nil || product.Enabled || product.VIPDiscount {
		t.Fatalf("update restored default true flags: %+v %v", product, err)
	}
}

func TestDuplicateUpgradeOrdersAndFulfillmentGuard(t *testing.T) {
	s, h, cookie := billingFixture(t)
	s.pay = stubPay{paid: true, amount: 9000}
	now := time.Now()
	exp := now.Add(20 * 24 * time.Hour)
	plus := Entitlement{UID: 41, Kind: productSubscription, Name: "Plus", Rank: 1, PaidAmount: 3000, PeriodDays: 30,
		StartsAt: now.Add(-10 * 24 * time.Hour), ExpiresAt: &exp, TrafficTotal: 500, ExtraTotal: 50}
	if err := s.db.Create(&plus).Error; err != nil {
		t.Fatal(err)
	}
	pro := Product{Kind: productSubscription, Name: "Pro", Rank: 2, Enabled: true, PriceCents: 10000, Currency: "CNY", ValidityDays: 30, TrafficBytes: 1000, ExtraTotal: 100, VIPDiscount: true}
	channel := PayChannel{Name: "pay", APIBase: "https://pay.example", PID: "1", Secret: "k", Method: "alipay", Enabled: true}
	if err := s.db.Create(&pro).Error; err != nil {
		t.Fatal(err)
	}
	if err := s.db.Create(&channel).Error; err != nil {
		t.Fatal(err)
	}
	first := postJSON(t, h, "/api/user/orders", map[string]any{"product_id": pro.ID, "channel_id": channel.ID}, cookie, 200)
	var created struct {
		Order PayOrder `json:"order"`
	}
	if err := json.Unmarshal(first.Body.Bytes(), &created); err != nil || created.Order.FromEntitlementID != plus.ID {
		t.Fatalf("upgrade order: %s %v", first.Body, err)
	}
	postJSON(t, h, "/api/user/orders", map[string]any{"product_id": pro.ID, "channel_id": channel.ID}, cookie, 409)

	other := created.Order
	other.ID = 0
	other.OutTradeNo = "UXDUP"
	other.Status = orderPending
	if err := s.db.Create(&other).Error; err != nil {
		t.Fatal(err)
	}
	if err := s.fulfillOrder(t.Context(), created.Order.OutTradeNo, "T1", created.Order.PayableAmount); err != nil {
		t.Fatal(err)
	}
	if err := s.fulfillOrder(t.Context(), "UXDUP", "T2", other.PayableAmount); err != nil {
		t.Fatal("second paid upgrade should fulfill as a standalone entitlement", err)
	}
	var fallback PayOrder
	if err := s.db.Where("out_trade_no = ?", "UXDUP").First(&fallback).Error; err != nil || fallback.Status != orderFulfilled || !fallback.UpgradeFallback {
		t.Fatalf("late duplicate upgrade was not recorded as fallback: %+v %v", fallback, err)
	}
	var granted Entitlement
	if err := s.db.Where("order_id = ?", fallback.ID).First(&granted).Error; err != nil || granted.TrafficUsed != 0 || granted.Superseded {
		t.Fatalf("fallback grant deducted source usage: %+v %v", granted, err)
	}
}

func TestLatePaidExpiredUpgradeFulfillsStandalone(t *testing.T) {
	s, h, cookie := billingFixture(t)
	now := time.Now()
	exp := now.Add(20 * 24 * time.Hour)
	plus := Entitlement{UID: 41, Kind: productSubscription, Name: "Plus", Rank: 1, PaidAmount: 3000, PeriodDays: 30,
		StartsAt: now.Add(-10 * 24 * time.Hour), ExpiresAt: &exp, TrafficTotal: 500, TrafficUsed: 300, ExtraTotal: 50, TotalUsed: 40}
	if err := s.db.Create(&plus).Error; err != nil {
		t.Fatal(err)
	}
	pro := Product{Kind: productSubscription, Name: "Pro", Rank: 2, Enabled: true, PriceCents: 10000, Currency: "CNY", ValidityDays: 30, TrafficBytes: 1000, ExtraTotal: 100, VIPDiscount: true}
	channel := PayChannel{Name: "pay", APIBase: "https://pay.example", PID: "1", Secret: "k", Method: "alipay", Enabled: true}
	if err := s.db.Create(&pro).Error; err != nil {
		t.Fatal(err)
	}
	if err := s.db.Create(&channel).Error; err != nil {
		t.Fatal(err)
	}

	first := postJSON(t, h, "/api/user/orders", map[string]any{"product_id": pro.ID, "channel_id": channel.ID}, cookie, 200)
	var orderA struct {
		Order PayOrder `json:"order"`
	}
	if err := json.Unmarshal(first.Body.Bytes(), &orderA); err != nil || orderA.Order.FromEntitlementID != plus.ID {
		t.Fatalf("upgrade order A: %s %v", first.Body, err)
	}
	if err := s.db.Model(&PayOrder{}).Where("id = ?", orderA.Order.ID).Updates(map[string]any{
		"status": orderExpired, "expires_at": now.Add(-time.Minute),
	}).Error; err != nil {
		t.Fatal(err)
	}

	second := postJSON(t, h, "/api/user/orders", map[string]any{"product_id": pro.ID, "channel_id": channel.ID}, cookie, 200)
	var orderB struct {
		Order PayOrder `json:"order"`
	}
	if err := json.Unmarshal(second.Body.Bytes(), &orderB); err != nil || orderB.Order.FromEntitlementID != plus.ID {
		t.Fatalf("upgrade order B after expiry: %s %v", second.Body, err)
	}

	if err := s.fulfillOrder(t.Context(), orderB.Order.OutTradeNo, "TB", orderB.Order.PayableAmount); err != nil {
		t.Fatal(err)
	}
	if err := s.fulfillOrder(t.Context(), orderA.Order.OutTradeNo, "TA", orderA.Order.PayableAmount); err != nil {
		t.Fatal("late-paid expired upgrade stranded the payment", err)
	}

	var from Entitlement
	if err := s.db.First(&from, plus.ID).Error; err != nil || !from.Superseded || from.TrafficUsed != 300 || from.TotalUsed != 40 {
		t.Fatalf("source entitlement after upgrades: %+v %v", from, err)
	}
	var fulfilledB, fulfilledA PayOrder
	if err := s.db.Where("out_trade_no = ?", orderB.Order.OutTradeNo).First(&fulfilledB).Error; err != nil || fulfilledB.Status != orderFulfilled || fulfilledB.UpgradeFallback {
		t.Fatalf("order B: %+v %v", fulfilledB, err)
	}
	if err := s.db.Where("out_trade_no = ?", orderA.Order.OutTradeNo).First(&fulfilledA).Error; err != nil || fulfilledA.Status != orderFulfilled || !fulfilledA.UpgradeFallback {
		t.Fatalf("order A fallback: %+v %v", fulfilledA, err)
	}
	var grantB, grantA Entitlement
	if err := s.db.Where("order_id = ?", fulfilledB.ID).First(&grantB).Error; err != nil || grantB.TrafficUsed != 300 || grantB.TotalUsed != 40 || grantB.Superseded {
		t.Fatalf("order B upgrade grant: %+v %v", grantB, err)
	}
	if err := s.db.Where("order_id = ?", fulfilledA.ID).First(&grantA).Error; err != nil || grantA.TrafficUsed != 0 || grantA.TotalUsed != 0 || grantA.Superseded {
		t.Fatalf("late order A deducted source usage again: %+v %v", grantA, err)
	}
}

func TestPaidRequestsStillEnforceRPM(t *testing.T) {
	s, h, _ := billingFixture(t)
	cfg := s.cfg
	cfg.Minimum, cfg.RPM, cfg.DailyLimit = 0, 2, 1
	s.activate(cfg, SettingsRow{Revision: 1})
	var a Account
	if err := s.db.First(&a, 41).Error; err != nil || a.Route == nil {
		t.Fatal(err)
	}
	now := time.Now()
	if retry, err := s.consume(t.Context(), a, a.membership(cfg, now), now, cfg.rules()[0]); err != nil || retry != 0 {
		t.Fatalf("free request: %d %v", retry, err)
	}
	if err := s.db.Create(&Entitlement{UID: 41, Kind: productPack, Name: "加量", ExtraTotal: 5, StartsAt: now}).Error; err != nil {
		t.Fatal(err)
	}
	check := func(want int) {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/internal/auth", nil)
		req.Header.Set("X-Gateway-Secret", s.gateway)
		req.Header.Set("Authorization", "Bearer sk-userAAAA")
		req.Header.Set("X-Original-URI", "/"+*a.Route+"/v1/models")
		out := httptest.NewRecorder()
		h.ServeHTTP(out, req)
		if out.Code != want {
			t.Fatalf("auth %d want %d: %s", out.Code, want, out.Body)
		}
	}
	check(204)
	check(429)
	if err := s.db.First(&a, 41).Error; err != nil || a.MinuteCount != 2 {
		t.Fatalf("paid requests did not increment or enforce RPM: %+v", a)
	}
}

func TestTrafficCacheRefreshAndClampAndRetry(t *testing.T) {
	s, _, _ := billingFixture(t)
	now := time.Now()
	if err := s.loadTrafficCache(t.Context(), 41, now); err != nil {
		t.Fatal(err)
	}
	if err := s.db.Create(&Entitlement{UID: 41, Kind: productPack, Name: "流量", TrafficTotal: 100, StartsAt: now}).Error; err != nil {
		t.Fatal(err)
	}
	_ = s.cache.Del(t.Context(), s.trafficKey(41)).Err()
	if err := s.applyTraffic(t.Context(), 41, "buy-1", 40, now); err != nil {
		t.Fatal(err)
	}
	var item Entitlement
	if err := s.db.Where("uid = ? AND name = ?", 41, "流量").First(&item).Error; err != nil || item.TrafficUsed != 40 {
		t.Fatalf("newly granted traffic was not visible: %+v %v", item, err)
	}
	if err := s.applyTraffic(t.Context(), 41, "big-1", 500, now); err != nil {
		t.Fatal(err)
	}
	if err := s.db.First(&item, item.ID).Error; err != nil || item.TrafficUsed != 100 {
		t.Fatalf("oversize request was not clamped: %+v %v", item, err)
	}
	ok, err := s.trafficAvailable(t.Context(), 41, now)
	if err != nil || ok {
		t.Fatal("later requests should be blocked after remaining traffic is clamped to 0")
	}

	if err := s.db.Migrator().DropTable(&TrafficReceipt{}); err != nil {
		t.Fatal(err)
	}
	if err := s.applyTraffic(t.Context(), 41, "retry-1", 10, now); err == nil {
		t.Fatal("expected persist failure")
	}
	if err := s.db.AutoMigrate(&TrafficReceipt{}); err != nil {
		t.Fatal(err)
	}
	if err := s.db.Model(&Entitlement{}).Where("id = ?", item.ID).Update("traffic_total", 200).Error; err != nil {
		t.Fatal(err)
	}
	_ = s.cache.Del(t.Context(), s.trafficKey(41)).Err()
	if err := s.applyTraffic(t.Context(), 41, "retry-1", 10, now); err != nil {
		t.Fatal("retry after receipt failure did not persist", err)
	}
	if err := s.db.First(&item, item.ID).Error; err != nil || item.TrafficUsed != 110 {
		t.Fatalf("retry did not deduct: %+v %v", item, err)
	}
}

func TestTrafficCacheInvalidatesOnEntitlementChanges(t *testing.T) {
	s, h, cookie := billingFixture(t)
	admin := postJSON(t, h, "/api/admin/login", map[string]string{"username": "admin", "password": "password-test"}, nil, 204).Result().Cookies()[0]
	now := time.Now()
	load := func() {
		t.Helper()
		if err := s.loadTrafficCache(t.Context(), 41, now); err != nil {
			t.Fatal(err)
		}
	}
	gone := func(step string) {
		t.Helper()
		if s.cache.Exists(t.Context(), s.trafficKey(41)).Val() != 0 {
			t.Fatalf("%s left a stale traffic cache", step)
		}
	}
	paidLeft := func() int64 {
		t.Helper()
		n, err := s.cache.HGet(t.Context(), s.trafficKey(41), "paid").Int64()
		if err != nil {
			t.Fatal(err)
		}
		return n
	}

	seed := Entitlement{UID: 41, Kind: productPack, Name: "种子流量", TrafficTotal: 50, StartsAt: now}
	if err := s.db.Create(&seed).Error; err != nil {
		t.Fatal(err)
	}
	load()
	if err := s.applyTraffic(t.Context(), 41, "seed-1", 50, now); err != nil {
		t.Fatal(err)
	}
	if paidLeft() != 0 {
		t.Fatalf("seed traffic remaining %d", paidLeft())
	}

	postJSON(t, h, "/api/admin/billing/entitlements", map[string]any{
		"uid": 41, "action": "grant", "traffic_bytes": 100,
	}, admin, 200)
	gone("grant")
	if err := s.applyTraffic(t.Context(), 41, "grant-1", 40, now); err != nil {
		t.Fatal("granted traffic was not visible after cache refresh", err)
	}
	var granted Entitlement
	if err := s.db.Where("uid = ? AND name = ?", 41, "手动加量").First(&granted).Error; err != nil || granted.TrafficUsed != 40 {
		t.Fatalf("grant deduction: %+v %v", granted, err)
	}

	load()
	postJSON(t, h, "/api/admin/billing/entitlements", map[string]any{
		"uid": 41, "action": "adjust", "entitlement_id": granted.ID, "traffic_bytes": 20,
	}, admin, 200)
	gone("adjust")
	load()
	if paidLeft() != 80 {
		t.Fatalf("adjusted remaining %d", paidLeft())
	}

	s.pay = stubPay{paid: true, amount: 1500}
	pack := Product{Kind: productPack, Name: "流量包", Enabled: true, PriceCents: 1500, Currency: "CNY", TrafficBytes: 70, VIPDiscount: true}
	channel := PayChannel{Name: "pay", APIBase: "https://pay.example", PID: "1", Secret: "k", Method: "alipay", Enabled: true}
	if err := s.db.Create(&pack).Error; err != nil {
		t.Fatal(err)
	}
	if err := s.db.Create(&channel).Error; err != nil {
		t.Fatal(err)
	}
	created := postJSON(t, h, "/api/user/orders", map[string]any{"product_id": pack.ID, "channel_id": channel.ID}, cookie, 200)
	var order struct {
		Order PayOrder `json:"order"`
	}
	if err := json.Unmarshal(created.Body.Bytes(), &order); err != nil {
		t.Fatal(err)
	}
	load()
	if err := s.fulfillOrder(t.Context(), order.Order.OutTradeNo, "T-PACK", order.Order.PayableAmount); err != nil {
		t.Fatal(err)
	}
	gone("fulfillment")
	load()
	if paidLeft() != 150 {
		t.Fatalf("fulfilled remaining %d", paidLeft())
	}

	plus := Entitlement{UID: 41, Kind: productSubscription, Name: "Plus", Rank: 1, PaidAmount: 3000, PeriodDays: 30,
		StartsAt: now.Add(-10 * 24 * time.Hour), TrafficTotal: 30, TrafficUsed: 10}
	exp := now.Add(20 * 24 * time.Hour)
	plus.ExpiresAt = &exp
	if err := s.db.Create(&plus).Error; err != nil {
		t.Fatal(err)
	}
	pro := Product{Kind: productSubscription, Name: "Pro", Rank: 2, Enabled: true, PriceCents: 10000, Currency: "CNY", ValidityDays: 30, TrafficBytes: 200, VIPDiscount: true}
	if err := s.db.Create(&pro).Error; err != nil {
		t.Fatal(err)
	}
	s.pay = stubPay{paid: true, amount: 0}
	upgrade := postJSON(t, h, "/api/user/orders", map[string]any{"product_id": pro.ID, "channel_id": channel.ID}, cookie, 200)
	var up struct {
		Order     PayOrder `json:"order"`
		Fulfilled bool     `json:"fulfilled"`
	}
	if err := json.Unmarshal(upgrade.Body.Bytes(), &up); err != nil || up.Order.FromEntitlementID != plus.ID {
		t.Fatalf("upgrade order: %s %v", upgrade.Body, err)
	}
	if !up.Fulfilled {
		s.pay = stubPay{paid: true, amount: up.Order.PayableAmount}
		load()
		if err := s.fulfillOrder(t.Context(), up.Order.OutTradeNo, "T-UP", up.Order.PayableAmount); err != nil {
			t.Fatal(err)
		}
	}
	gone("upgrade")
	load()
	if paidLeft() <= 150 {
		t.Fatalf("upgrade remaining %d", paidLeft())
	}

	load()
	beforeRevoke := paidLeft()
	if err := s.db.First(&granted, granted.ID).Error; err != nil {
		t.Fatal(err)
	}
	postJSON(t, h, "/api/admin/billing/entitlements", map[string]any{
		"uid": 41, "action": "revoke", "entitlement_id": granted.ID,
	}, admin, 200)
	gone("revoke")
	load()
	if paidLeft() != beforeRevoke-granted.trafficLeft() {
		t.Fatalf("revoked grant still counted in cache: before %d after %d left %d", beforeRevoke, paidLeft(), granted.trafficLeft())
	}
}

func TestMoneyAndQueryPaidHardening(t *testing.T) {
	if _, err := parseYuan("1.234"); err == nil {
		t.Fatal("accepted more than 2 decimal places")
	}
	if cents, err := parseYuan("15.00"); err != nil || cents != 1500 {
		t.Fatalf("parseYuan: %d %v", cents, err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"code":0,"status":1,"trade_no":"T","money":"15.00"}`))
	}))
	defer server.Close()
	paid, _, _, err := newEPay().QueryPaid(t.Context(), PayChannel{APIBase: server.URL, PID: "1", Secret: "k"}, "UX")
	if err != nil || paid {
		t.Fatalf("status=1 without code=1 must not count as paid: %v %v", paid, err)
	}

	s, h, cookie := billingFixture(t)
	s.pay = stubPay{paid: true, amount: 1500}
	product := Product{Kind: productPack, Name: "包", Enabled: true, PriceCents: 1500, Currency: "CNY", ExtraTotal: 1, VIPDiscount: true}
	channel := PayChannel{Name: "pay", APIBase: "https://pay.example", PID: "1001", Secret: "secret-key", Method: "alipay", Enabled: true}
	if err := s.db.Create(&product).Error; err != nil {
		t.Fatal(err)
	}
	if err := s.db.Create(&channel).Error; err != nil {
		t.Fatal(err)
	}
	out := postJSON(t, h, "/api/user/orders", map[string]any{"product_id": product.ID, "channel_id": channel.ID}, cookie, 200)
	var created struct {
		Order PayOrder `json:"order"`
	}
	_ = json.Unmarshal(out.Body.Bytes(), &created)
	notify := url.Values{}
	notify.Set("pid", "1001")
	notify.Set("out_trade_no", created.Order.OutTradeNo)
	notify.Set("trade_status", "TRADE_SUCCESS")
	notify.Set("sign", epaySign(notify, "secret-key"))
	req := httptest.NewRequest(http.MethodPost, "/api/pay/notify", nil)
	req.URL.RawQuery = notify.Encode()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Body.String() != "fail" {
		t.Fatal("missing money must fail closed")
	}
}

func TestMAPICheckoutUsesPayURL(t *testing.T) {
	var got url.Values
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/mapi.php" || r.Method != http.MethodPost {
			t.Errorf("unexpected mapi request %s %s", r.Method, r.URL.Path)
		}
		_ = r.ParseForm()
		got = r.Form
		if r.Form.Get("sign_type") != "MD5" || !epayVerify(r.Form, "edge-secret") {
			t.Errorf("mapi signature rejected: %v", r.Form)
		}
		_, _ = w.Write([]byte(`{"code":1,"payurl":"https://pay.openrealm.dev/checkout/abc"}`))
	}))
	defer server.Close()
	channel := PayChannel{APIBase: server.URL, PID: "1001", Secret: "edge-secret", Method: "usdt", CheckoutMode: "mapi"}
	order := PayOrder{OutTradeNo: "UXMAPI", ProductName: "Pro", PayableAmount: 1500}
	payURL, err := newEPay().CheckoutURL(t.Context(), channel, order, "https://fast.example/api/pay/notify", "https://fast.example/api/pay/return", "203.0.113.9")
	if err != nil || payURL != "https://pay.openrealm.dev/checkout/abc" {
		t.Fatalf("mapi payurl: %q %v", payURL, err)
	}
	if got.Get("clientip") != "203.0.113.9" || got.Get("out_trade_no") != "UXMAPI" {
		t.Fatalf("mapi form: %v", got)
	}
	classic := PayChannel{APIBase: "https://pay.example", CheckoutMode: "submit"}
	submit, err := newEPay().CheckoutURL(t.Context(), classic, order, "https://n", "https://r", "")
	if err != nil || !strings.HasPrefix(submit, "https://pay.example/submit.php?") {
		t.Fatalf("classic submit url: %s %v", submit, err)
	}
	auto := PayChannel{APIBase: "https://pay.openrealm.dev/payments/epay/v1/order/create-transaction", CheckoutMode: "auto"}
	if !useMAPI(auto) {
		t.Fatal("GMPay Edge base should auto-detect mapi")
	}
}

func TestConcurrentUpgradeCreate(t *testing.T) {
	s, h, cookie := billingFixture(t)
	now := time.Now()
	exp := now.Add(10 * 24 * time.Hour)
	plus := Entitlement{UID: 41, Kind: productSubscription, Name: "Plus", Rank: 1, PaidAmount: 2000, StartsAt: now, ExpiresAt: &exp, ExtraTotal: 10}
	pro := Product{Kind: productSubscription, Name: "Pro", Rank: 2, Enabled: true, PriceCents: 8000, Currency: "CNY", ValidityDays: 30, ExtraTotal: 20, VIPDiscount: true}
	channel := PayChannel{Name: "pay", APIBase: "https://pay.example", PID: "1", Secret: "k", Method: "alipay", Enabled: true}
	if err := s.db.Create(&plus).Error; err != nil {
		t.Fatal(err)
	}
	if err := s.db.Create(&pro).Error; err != nil {
		t.Fatal(err)
	}
	if err := s.db.Create(&channel).Error; err != nil {
		t.Fatal(err)
	}
	var accepted atomic.Int64
	var wg sync.WaitGroup
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			raw, _ := json.Marshal(map[string]any{"product_id": pro.ID, "channel_id": channel.ID})
			req := httptest.NewRequest(http.MethodPost, "/api/user/orders", bytes.NewReader(raw))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("X-UriExpress", "1")
			req.AddCookie(cookie)
			out := httptest.NewRecorder()
			h.ServeHTTP(out, req)
			if out.Code == 200 {
				accepted.Add(1)
			}
		}()
	}
	wg.Wait()
	if accepted.Load() != 1 {
		t.Fatalf("accepted %d concurrent upgrade orders", accepted.Load())
	}
}
