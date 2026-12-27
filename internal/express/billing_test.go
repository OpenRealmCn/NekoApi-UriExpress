package express

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"
)

type stubPay struct {
	paid        bool
	amount      int64
	checkoutErr error
}

func (s stubPay) CheckoutURL(context.Context, PayChannel, PayOrder, string, string, string) (string, error) {
	if s.checkoutErr != nil {
		return "", s.checkoutErr
	}
	return "https://pay.example/submit.php", nil
}
func (s stubPay) VerifyNotify(channel PayChannel, values url.Values) error {
	return (&epayProvider{}).VerifyNotify(channel, values)
}
func (s stubPay) QueryPaid(context.Context, PayChannel, string) (bool, string, int64, error) {
	return s.paid, "TRADE1", s.amount, nil
}

func billingFixture(t *testing.T) (*Service, http.Handler, *http.Cookie) {
	t.Helper()
	s, h := fixture(t)
	s.pay = stubPay{paid: true}
	used := 100 * s.cfg.QuotaPerUnit
	if _, err := s.change(t.Context(), Identity{UID: 41, Used: &used}, "bind", nil); err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(map[string]string{"key": "sk-userAAAA"})
	req := httptest.NewRequest("POST", "/api/user/login", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-UriExpress", "1")
	out := httptest.NewRecorder()
	h.ServeHTTP(out, req)
	if out.Code != 204 {
		t.Fatalf("login: %d %s", out.Code, out.Body)
	}
	return s, h, out.Result().Cookies()[0]
}

func postJSON(t *testing.T, h http.Handler, path string, data any, cookie *http.Cookie, want int) *httptest.ResponseRecorder {
	t.Helper()
	raw, _ := json.Marshal(data)
	req := httptest.NewRequest("POST", path, bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-UriExpress", "1")
	if cookie != nil {
		req.AddCookie(cookie)
	}
	out := httptest.NewRecorder()
	h.ServeHTTP(out, req)
	if out.Code != want {
		t.Fatalf("%s: %d want %d: %s", path, out.Code, want, out.Body)
	}
	return out
}

func TestVIPDiscountAndOrderSnapshot(t *testing.T) {
	q := quotePrice(1000, 2, 20, true)
	if q.PayableAmount != 800 || q.DiscountRate != 20 || q.OriginalAmount != 1000 || q.VIPLevel != 2 {
		t.Fatalf("discount quote: %+v", q)
	}
	if full := quotePrice(1000, 2, 20, false); full.PayableAmount != 1000 || full.DiscountRate != 0 {
		t.Fatalf("opt-out discount: %+v", full)
	}
	if unset := quotePrice(1000, 1, 0, true); unset.PayableAmount != 1000 {
		t.Fatalf("unset discount should keep full price: %+v", unset)
	}

	s, h, cookie := billingFixture(t)
	cfg := s.cfg
	cfg.Minimum, cfg.Discount = 0, 0
	cfg.HigherTiers = []Tier{{Minimum: 100, RPM: 120, Discount: 25}}
	s.activate(cfg, SettingsRow{Revision: 1})
	product := Product{Kind: productPack, Name: "流量包", Enabled: true, PriceCents: 2000, Currency: "CNY", TrafficBytes: 1 << 30, VIPDiscount: true}
	if err := s.db.Create(&product).Error; err != nil {
		t.Fatal(err)
	}
	channel := PayChannel{Name: "测试", APIBase: "https://pay.example", PID: "1001", Secret: "secret-key", Method: "alipay", Enabled: true}
	if err := s.db.Create(&channel).Error; err != nil {
		t.Fatal(err)
	}
	out := postJSON(t, h, "/api/user/orders", map[string]any{"product_id": product.ID, "channel_id": channel.ID, "amount": 1, "price": 1}, cookie, 200)
	var created struct {
		Order PayOrder `json:"order"`
		Quote Quote    `json:"quote"`
	}
	if err := json.Unmarshal(out.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if created.Order.OriginalAmount != 2000 || created.Order.VIPLevel != 2 || created.Order.DiscountRate != 25 ||
		created.Order.VIPDiscountRate != 25 || created.Order.PayableAmount != 1500 || created.Quote.PayableAmount != 1500 {
		t.Fatalf("order snapshot trusted the wrong price: %+v", created)
	}
}

func TestQuotaStackingAndByteDeduction(t *testing.T) {
	s, _, _ := billingFixture(t)
	cfg := s.cfg
	cfg.Minimum, cfg.RPM, cfg.DailyLimit = 0, 10, 1
	s.activate(cfg, SettingsRow{Revision: 1})
	var a Account
	if err := s.db.First(&a, 41).Error; err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	if retry, err := s.consume(t.Context(), a, a.membership(cfg, now), now, cfg.rules()[0]); err != nil || retry != 0 {
		t.Fatalf("free quota should be consumed first: %d %v", retry, err)
	}
	if err := s.db.First(&a, 41).Error; err != nil {
		t.Fatal(err)
	}
	if retry, err := s.consume(t.Context(), a, a.membership(cfg, now), now, cfg.rules()[0]); err != nil || retry == 0 {
		t.Fatal("vip daily limit should reject before paid fallback")
	}
	item := Entitlement{UID: 41, Kind: productPack, Name: "加量", ExtraTotal: 2, TrafficTotal: 1000, StartsAt: now}
	if err := s.db.Create(&item).Error; err != nil {
		t.Fatal(err)
	}
	ok, err := s.consumePaidRequest(t.Context(), 41, now)
	if err != nil || !ok {
		t.Fatalf("paid fallback: %v %v", ok, err)
	}
	if err := s.applyTraffic(t.Context(), 41, "req-1", 400, now); err != nil {
		t.Fatal(err)
	}
	if err := s.applyTraffic(t.Context(), 41, "req-1", 400, now); err != nil {
		t.Fatal(err)
	}
	if err := s.db.First(&item, item.ID).Error; err != nil || item.TrafficUsed != 400 || item.TotalUsed != 1 {
		t.Fatalf("byte deduction or idempotent receipt failed: %+v %v", item, err)
	}
}

func TestAdminChannelSecretAcceptedAndMasked(t *testing.T) {
	s, h := fixture(t)
	admin := postJSON(t, h, "/api/admin/login", map[string]string{"username": "admin", "password": "password-test"}, nil, 204).Result().Cookies()[0]
	out := postJSON(t, h, "/api/admin/billing/channels", map[string]any{
		"name": "本地", "api_base": "http://127.0.0.1:18081", "pid": "1001", "secret": "local-secret", "method": "alipay", "enabled": true,
	}, admin, 200)
	if bytes.Contains(out.Body.Bytes(), []byte("local-secret")) {
		t.Fatal("channel secret leaked in admin response")
	}
	var list struct {
		Items []PayChannel `json:"items"`
	}
	if err := json.Unmarshal(out.Body.Bytes(), &list); err != nil || len(list.Items) != 1 || !list.Items[0].SecretSet || list.Items[0].Secret != "" {
		t.Fatalf("channel secret was not stored and masked: %+v %v", list, err)
	}
	var saved PayChannel
	if err := s.db.First(&saved).Error; err != nil || saved.Secret != "local-secret" {
		t.Fatal("channel secret was not persisted", err)
	}
}

func TestEPaySignatureAndIdempotentFulfillment(t *testing.T) {
	values := url.Values{}
	values.Set("pid", "1001")
	values.Set("trade_no", "T9")
	values.Set("out_trade_no", "UXTEST")
	values.Set("type", "usdt")
	values.Set("name", "Pro")
	values.Set("money", "15.00")
	values.Set("trade_status", "TRADE_SUCCESS")
	values.Set("sign", epaySign(values, "secret-key"))
	values.Set("sign_type", "MD5")
	if !epayVerify(values, "secret-key") {
		t.Fatal("valid epay signature rejected")
	}
	values.Set("money", "15.01")
	if epayVerify(values, "secret-key") {
		t.Fatal("tampered notify accepted")
	}

	s, h, cookie := billingFixture(t)
	s.pay = stubPay{paid: true, amount: 1500}
	product := Product{Kind: productPack, Name: "包", Enabled: true, PriceCents: 1500, Currency: "CNY", ExtraTotal: 9, VIPDiscount: true}
	channel := PayChannel{Name: "GMPay", APIBase: "https://gmpay.example", PID: "1001", Secret: "secret-key", Method: "usdt", Enabled: true}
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
	notify.Set("trade_no", "T9")
	notify.Set("out_trade_no", created.Order.OutTradeNo)
	notify.Set("type", "usdt")
	notify.Set("name", "包")
	notify.Set("money", moneyYuan(created.Order.PayableAmount))
	notify.Set("trade_status", "TRADE_SUCCESS")
	notify.Set("sign", epaySign(notify, "secret-key"))
	notify.Set("sign_type", "MD5")
	for range 2 {
		req := httptest.NewRequest("POST", "/api/pay/notify", bytes.NewBufferString(notify.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != 200 || rec.Body.String() != "success" {
			t.Fatalf("notify: %d %s", rec.Code, rec.Body)
		}
	}
	var n int64
	s.db.Model(&Entitlement{}).Where("uid = ?", 41).Count(&n)
	if n != 1 {
		t.Fatalf("duplicate callback credited %d times", n)
	}
}

func TestUpgradeCreditQuotaAndNoRollover(t *testing.T) {
	now := time.Date(2026, 12, 27, 0, 0, 0, 0, time.UTC)
	start := now.Add(-15 * 24 * time.Hour)
	exp := start.Add(30 * 24 * time.Hour)
	credit := upgradeCredit(3000, start, &exp, now)
	if credit < 1400 || credit > 1600 {
		t.Fatalf("prorated credit %d", credit)
	}
	q := applyUpgradeQuote(quotePrice(10000, 2, 10, true), credit, 7, 300, 40, 1000, 100)
	if q.FromEntitlementID != 7 || q.UpgradeCredit != credit || q.PayableAmount != max(0, 9000-credit) ||
		q.NewTrafficRemain != 700 || q.NewRequestRemain != 60 || q.UsedTraffic != 300 {
		t.Fatalf("upgrade quote: %+v", q)
	}

	s, _, _ := billingFixture(t)
	plus := Entitlement{
		UID: 41, Kind: productSubscription, Name: "Plus", Rank: 1, PaidAmount: 3000, PeriodDays: 30,
		StartsAt: start, ExpiresAt: &exp, TrafficTotal: 500, TrafficUsed: 300, ExtraTotal: 50, TotalUsed: 40,
	}
	if err := s.db.Create(&plus).Error; err != nil {
		t.Fatal(err)
	}
	pro := Product{Kind: productSubscription, Name: "Pro", Rank: 2, Enabled: true, PriceCents: 10000, Currency: "CNY", ValidityDays: 30, TrafficBytes: 1000, ExtraTotal: 100, VIPDiscount: true}
	if err := s.db.Create(&pro).Error; err != nil {
		t.Fatal(err)
	}
	quote, current, err := s.quoteOrder(t.Context(), 41, pro, &Membership{Level: 1, Tier: Tier{Discount: 0}}, now)
	if err != nil || current == nil || quote.FromEntitlementID != plus.ID || quote.NewTrafficRemain != 700 {
		t.Fatalf("upgrade quote from active plus: %+v %+v %v", quote, current, err)
	}
	order := PayOrder{OutTradeNo: "UXUP", UID: 41, ProductID: pro.ID, ChannelID: 1, Status: orderPending, OriginalAmount: quote.OriginalAmount,
		PayableAmount: quote.PayableAmount, UpgradeCredit: quote.UpgradeCredit, FromEntitlementID: quote.FromEntitlementID,
		Currency: "CNY", ProductName: "Pro", ProductKind: productSubscription, Snapshot: snapshotProduct(pro), ExpiresAt: now.Add(time.Hour)}
	if err := s.db.Create(&order).Error; err != nil {
		t.Fatal(err)
	}
	if err := s.fulfillOrder(t.Context(), "UXUP", "T", quote.PayableAmount); err != nil {
		t.Fatal(err)
	}
	var old, neu Entitlement
	if err := s.db.First(&old, plus.ID).Error; err != nil || !old.Superseded {
		t.Fatal("plus should be superseded", err)
	}
	if err := s.db.Where("order_id = ?", order.ID).First(&neu).Error; err != nil || neu.TrafficUsed != 300 || neu.TrafficTotal != 1000 || neu.Rank != 2 {
		t.Fatalf("upgrade grant: %+v %v", neu, err)
	}

	expiredAt := now.Add(-time.Minute)
	dead := Entitlement{UID: 41, Kind: productPack, Name: "过期包", TrafficTotal: 999, StartsAt: now.Add(-time.Hour), ExpiresAt: &expiredAt}
	if err := s.db.Create(&dead).Error; err != nil {
		t.Fatal(err)
	}
	boost, err := s.boostOf(t.Context(), 41, now)
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range boost.Items {
		if item.ID == dead.ID {
			t.Fatal("expired unused quota rolled over")
		}
	}
}

func TestOrderTimeoutAndLateReconcile(t *testing.T) {
	s, _, _ := billingFixture(t)
	s.pay = stubPay{paid: true, amount: 800}
	if err := s.db.Model(&BillingRow{}).Where("id = 1").Updates(map[string]any{"order_ttl_minutes": 5, "order_ttl_seconds": 300}).Error; err != nil {
		t.Fatal(err)
	}
	channel := PayChannel{Name: "USDT", APIBase: "https://gmpay.example", PID: "1", Secret: "k", Method: "usdt", Enabled: true, TimeoutMinutes: 90}
	if err := s.db.Create(&channel).Error; err != nil {
		t.Fatal(err)
	}
	if s.orderTTL(channel) != 90*time.Minute {
		t.Fatalf("channel override: %s", s.orderTTL(channel))
	}
	channel.TimeoutMinutes = 0
	if s.orderTTL(channel) != 5*time.Minute {
		t.Fatalf("global timeout: %s", s.orderTTL(channel))
	}
	product := Product{Kind: productPack, Name: "包", Enabled: true, PriceCents: 800, Currency: "CNY", ExtraTotal: 3, VIPDiscount: true}
	if err := s.db.Create(&product).Error; err != nil {
		t.Fatal(err)
	}
	order := PayOrder{OutTradeNo: "UXLATE", UID: 41, ProductID: product.ID, ChannelID: channel.ID, Status: orderPending,
		OriginalAmount: 800, PayableAmount: 800, Currency: "CNY", ProductName: "包", ProductKind: productPack,
		Snapshot: snapshotProduct(product), ExpiresAt: time.Now().Add(-time.Minute)}
	if err := s.db.Create(&order).Error; err != nil {
		t.Fatal(err)
	}
	if err := s.expirePending(t.Context(), time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := s.db.Where("out_trade_no = ?", "UXLATE").First(&order).Error; err != nil || order.Status != orderExpired {
		t.Fatalf("sweeper did not close pending order: %+v %v", order, err)
	}
	if err := s.reconcileOrder(t.Context(), "UXLATE"); err != nil {
		t.Fatal(err)
	}
	if err := s.db.Where("out_trade_no = ?", "UXLATE").First(&order).Error; err != nil || order.Status != orderFulfilled {
		t.Fatalf("late payment was not fulfilled: %+v %v", order, err)
	}
}
