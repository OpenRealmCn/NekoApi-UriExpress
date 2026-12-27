package express

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
)

func getJSON(t *testing.T, h http.Handler, path string, cookie *http.Cookie, want int) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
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

func deleteJSON(t *testing.T, h http.Handler, path string, cookie *http.Cookie, want int) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodDelete, path, bytes.NewReader([]byte("{}")))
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

func loginKey(t *testing.T, h http.Handler, key string) *http.Cookie {
	t.Helper()
	return postJSON(t, h, "/api/user/login", map[string]string{"key": key}, nil, 204).Result().Cookies()[0]
}

func adminCookie(t *testing.T, h http.Handler) *http.Cookie {
	t.Helper()
	return postJSON(t, h, "/api/admin/login", map[string]string{"username": "admin", "password": "password-test"}, nil, 204).Result().Cookies()[0]
}

func TestAdminEditPayChannelPersistsPIDAndSecret(t *testing.T) {
	s, h := fixture(t)
	admin := adminCookie(t, h)
	created := postJSON(t, h, "/api/admin/billing/channels", map[string]any{
		"name": "原通道", "api_base": "http://127.0.0.1:18081", "pid": "1001", "secret": "keep-secret",
		"method": "alipay", "enabled": true, "checkout_mode": "auto", "label": "支付宝", "icon": "https://pay.example/a.png",
	}, admin, 200)
	var list struct {
		Items []PayChannel `json:"items"`
	}
	if err := json.Unmarshal(created.Body.Bytes(), &list); err != nil || len(list.Items) != 1 {
		t.Fatalf("create channel: %s %v", created.Body, err)
	}
	id := list.Items[0].ID
	var storedPID string
	if err := s.db.Raw("SELECT p_id FROM pay_channels WHERE id = ?", id).Scan(&storedPID).Error; err != nil || storedPID != "1001" {
		t.Fatalf("existing deployments store PID in p_id: %q %v", storedPID, err)
	}

	edited := postJSON(t, h, "/api/admin/billing/channels", map[string]any{
		"id": id, "name": "新通道", "api_base": "https://pay.example/v2", "pid": "2002", "secret": "",
		"method": "wxpay", "enabled": false, "sort": 3, "timeout_minutes": 45, "checkout_mode": "mapi",
		"label": "微信", "icon": "https://pay.example/w.png",
	}, admin, 200)
	if bytes.Contains(edited.Body.Bytes(), []byte("keep-secret")) {
		t.Fatal("channel secret leaked after edit")
	}
	var saved PayChannel
	if err := s.db.First(&saved, id).Error; err != nil {
		t.Fatal(err)
	}
	if saved.Name != "新通道" || saved.APIBase != "https://pay.example/v2" || saved.PID != "2002" || saved.Method != "wxpay" ||
		saved.Enabled || saved.Sort != 3 || saved.TimeoutMinutes != 45 || saved.CheckoutMode != "mapi" ||
		saved.Label != "微信" || saved.Icon != "https://pay.example/w.png" || saved.Secret != "keep-secret" {
		t.Fatalf("empty secret edit did not persist channel fields: %+v", saved)
	}
	if err := s.db.Raw("SELECT p_id FROM pay_channels WHERE id = ?", id).Scan(&storedPID).Error; err != nil || storedPID != "2002" {
		t.Fatalf("edited PID was not written to p_id: %q %v", storedPID, err)
	}

	postJSON(t, h, "/api/admin/billing/channels", map[string]any{
		"id": id, "name": "新通道", "api_base": "https://pay.example/v2", "pid": "2002", "secret": "rotated-secret",
		"method": "wxpay", "enabled": true, "sort": 3, "timeout_minutes": 45, "checkout_mode": "submit",
		"label": "微信", "icon": "https://pay.example/w.png",
	}, admin, 200)
	if err := s.db.First(&saved, id).Error; err != nil || saved.Secret != "rotated-secret" || saved.CheckoutMode != "submit" || !saved.Enabled {
		t.Fatalf("secret rotation failed: %+v %v", saved, err)
	}
}

func TestLimitedKeyCanPurchaseBoostWithoutQuotaLeak(t *testing.T) {
	s, h, _ := billingFixture(t)
	cfg := s.cfg
	cfg.Minimum, cfg.Discount = 0, 0
	cfg.HigherTiers = []Tier{{Minimum: 100, RPM: 120, Discount: 25}}
	s.activate(cfg, SettingsRow{Revision: 1})
	product := Product{Kind: productPack, Name: "流量包", Enabled: true, PriceCents: 2000, Currency: "CNY", TrafficBytes: 1 << 30, VIPDiscount: true}
	channel := PayChannel{Name: "测试", APIBase: "https://pay.example", PID: "1001", Secret: "secret-key", Method: "alipay", Enabled: true}
	if err := s.db.Create(&product).Error; err != nil {
		t.Fatal(err)
	}
	if err := s.db.Create(&channel).Error; err != nil {
		t.Fatal(err)
	}

	limited := loginKey(t, h, "sk-limitedA")
	me := getJSON(t, h, "/api/user/me", limited, 200)
	var profile struct {
		Profile Profile `json:"profile"`
	}
	if err := json.Unmarshal(me.Body.Bytes(), &profile); err != nil {
		t.Fatal(err)
	}
	if profile.Profile.Used != nil || profile.Profile.Membership != nil {
		t.Fatalf("limited session leaked account quota: %+v", profile.Profile)
	}
	if profile.Profile.Balance != nil && profile.Profile.Balance.Account != nil {
		t.Fatal("limited session leaked account balance")
	}

	catalogOut := getJSON(t, h, "/api/user/billing", limited, 200)
	if bytes.Contains(catalogOut.Body.Bytes(), []byte(`"daily_used"`)) || bytes.Contains(catalogOut.Body.Bytes(), []byte(`"minute_used"`)) ||
		bytes.Contains(catalogOut.Body.Bytes(), []byte(`"daily_remaining"`)) {
		t.Fatalf("billing catalog leaked quota stats: %s", catalogOut.Body)
	}
	var catalog struct {
		Enabled  bool `json:"enabled"`
		Products []struct {
			Product
			Quote
		} `json:"products"`
		Channels   []PayChannel    `json:"channels"`
		Boost      BoostView       `json:"boost"`
		Membership json.RawMessage `json:"membership"`
	}
	if err := json.Unmarshal(catalogOut.Body.Bytes(), &catalog); err != nil {
		t.Fatal(err)
	}
	if !catalog.Enabled || len(catalog.Products) != 1 || catalog.Products[0].PayableAmount != 1500 || catalog.Products[0].DiscountRate != 25 {
		t.Fatalf("limited session should still receive stored VIP pricing: %+v", catalog)
	}
	if string(catalog.Membership) != "null" {
		t.Fatalf("billing membership leaked for limited session: %s", catalog.Membership)
	}

	created := postJSON(t, h, "/api/user/orders", map[string]any{"product_id": product.ID, "channel_id": channel.ID}, limited, 200)
	var order struct {
		Order PayOrder `json:"order"`
	}
	if err := json.Unmarshal(created.Body.Bytes(), &order); err != nil || order.Order.PayableAmount != 1500 {
		t.Fatalf("limited session order: %s %v", created.Body, err)
	}
	s.pay = stubPay{paid: true, amount: order.Order.PayableAmount}
	if err := s.fulfillOrder(t.Context(), order.Order.OutTradeNo, "T-LIMIT", order.Order.PayableAmount); err != nil {
		t.Fatal(err)
	}
	status := getJSON(t, h, "/api/user/orders/"+order.Order.OutTradeNo, limited, 200)
	var paid PayOrder
	if err := json.Unmarshal(status.Body.Bytes(), &paid); err != nil || paid.Status != orderFulfilled {
		t.Fatalf("limited session order status: %s %v", status.Body, err)
	}
	history := getJSON(t, h, "/api/user/orders", limited, 200)
	if !bytes.Contains(history.Body.Bytes(), []byte(order.Order.OutTradeNo)) {
		t.Fatalf("limited session could not list orders: %s", history.Body)
	}
	after := getJSON(t, h, "/api/user/billing", limited, 200)
	if err := json.Unmarshal(after.Body.Bytes(), &catalog); err != nil || len(catalog.Boost.Items) != 1 {
		t.Fatalf("limited session missing boost entitlements: %s %v", after.Body, err)
	}
	me = getJSON(t, h, "/api/user/me", limited, 200)
	if err := json.Unmarshal(me.Body.Bytes(), &profile); err != nil || profile.Profile.Boost == nil || len(profile.Profile.Boost.Items) != 1 {
		t.Fatalf("limited dashboard missing boost: %s %v", me.Body, err)
	}
	if profile.Profile.Used != nil || profile.Profile.Membership != nil {
		t.Fatal("boost view leaked membership after purchase")
	}
}

func TestUnknownUsagePaysFullPrice(t *testing.T) {
	s, h := fixture(t)
	limited := loginKey(t, h, "sk-limitedA")
	admin := adminCookie(t, h)
	postJSON(t, h, "/api/admin/accounts/41", map[string]any{"action": "grant"}, admin, 200)
	cfg := s.cfg
	cfg.Discount = 40
	s.activate(cfg, SettingsRow{Revision: 1})
	product := Product{Kind: productPack, Name: "原价包", Enabled: true, PriceCents: 1000, Currency: "CNY", ExtraTotal: 3, VIPDiscount: true}
	channel := PayChannel{Name: "测试", APIBase: "https://pay.example", PID: "1", Secret: "k", Method: "alipay", Enabled: true}
	if err := s.db.Create(&product).Error; err != nil {
		t.Fatal(err)
	}
	if err := s.db.Create(&channel).Error; err != nil {
		t.Fatal(err)
	}
	var a Account
	if err := s.db.First(&a, 41).Error; err != nil || a.Used != nil {
		t.Fatalf("grant-only account should keep used=nil: %+v %v", a, err)
	}
	out := postJSON(t, h, "/api/user/orders", map[string]any{"product_id": product.ID, "channel_id": channel.ID}, limited, 200)
	var created struct {
		Order PayOrder `json:"order"`
		Quote Quote    `json:"quote"`
	}
	if err := json.Unmarshal(out.Body.Bytes(), &created); err != nil || created.Quote.PayableAmount != 1000 || created.Quote.VIPLevel != 0 || created.Quote.DiscountRate != 0 {
		t.Fatalf("used=nil should bill VIP 0: %s %v", out.Body, err)
	}
}

func TestAdminDeleteCatalogKeepsHistory(t *testing.T) {
	s, h, cookie := billingFixture(t)
	admin := adminCookie(t, h)
	product := Product{Kind: productPack, Name: "可删包", Enabled: true, PriceCents: 800, Currency: "CNY", ExtraTotal: 4, VIPDiscount: true}
	channel := PayChannel{Name: "可删通道", APIBase: "https://pay.example", PID: "1", Secret: "k", Method: "alipay", Enabled: true}
	if err := s.db.Create(&product).Error; err != nil {
		t.Fatal(err)
	}
	if err := s.db.Create(&channel).Error; err != nil {
		t.Fatal(err)
	}
	created := postJSON(t, h, "/api/user/orders", map[string]any{"product_id": product.ID, "channel_id": channel.ID}, cookie, 200)
	var order struct {
		Order PayOrder `json:"order"`
	}
	if err := json.Unmarshal(created.Body.Bytes(), &order); err != nil {
		t.Fatal(err)
	}
	if err := s.fulfillOrder(t.Context(), order.Order.OutTradeNo, "T-DEL", order.Order.PayableAmount); err != nil {
		t.Fatal(err)
	}

	deleteJSON(t, h, "/api/admin/billing/products/"+strconv.FormatUint(product.ID, 10), admin, 200)
	var products int64
	s.db.Model(&Product{}).Where("id = ?", product.ID).Count(&products)
	if products != 0 {
		t.Fatal("product was not deleted")
	}
	var kept PayOrder
	if err := s.db.Where("out_trade_no = ?", order.Order.OutTradeNo).First(&kept).Error; err != nil || kept.Snapshot == "" || kept.ProductName != "可删包" {
		t.Fatalf("order snapshot changed after product delete: %+v %v", kept, err)
	}
	var granted Entitlement
	if err := s.db.Where("order_id = ?", kept.ID).First(&granted).Error; err != nil || granted.Name != "可删包" || granted.Revoked {
		t.Fatalf("entitlement changed after product delete: %+v %v", granted, err)
	}

	deleteJSON(t, h, "/api/admin/billing/channels/"+strconv.FormatUint(channel.ID, 10), admin, 200)
	listed := getJSON(t, h, "/api/admin/billing/orders", admin, 200)
	if !bytes.Contains(listed.Body.Bytes(), []byte(order.Order.OutTradeNo)) {
		t.Fatalf("historical order disappeared after channel delete: %s", listed.Body)
	}
	userOrder := getJSON(t, h, "/api/user/orders/"+order.Order.OutTradeNo, cookie, 200)
	if !bytes.Contains(userOrder.Body.Bytes(), []byte(order.Order.OutTradeNo)) {
		t.Fatalf("user order failed after channel delete: %s", userOrder.Body)
	}

	var events []Event
	if err := s.db.Where("action IN ?", []string{"billing_product_delete", "billing_channel_delete"}).Find(&events).Error; err != nil || len(events) != 2 {
		t.Fatalf("missing delete audit events: %+v %v", events, err)
	}
}

func TestAdminManualFulfillAndDeleteOrder(t *testing.T) {
	s, h, cookie := billingFixture(t)
	admin := adminCookie(t, h)
	product := Product{Kind: productPack, Name: "补单包", Enabled: true, PriceCents: 900, Currency: "CNY", ExtraTotal: 5, VIPDiscount: true}
	channel := PayChannel{Name: "pay", APIBase: "https://pay.example", PID: "1", Secret: "k", Method: "alipay", Enabled: true}
	if err := s.db.Create(&product).Error; err != nil {
		t.Fatal(err)
	}
	if err := s.db.Create(&channel).Error; err != nil {
		t.Fatal(err)
	}
	created := postJSON(t, h, "/api/user/orders", map[string]any{"product_id": product.ID, "channel_id": channel.ID}, cookie, 200)
	var order struct {
		Order PayOrder `json:"order"`
	}
	if err := json.Unmarshal(created.Body.Bytes(), &order); err != nil {
		t.Fatal(err)
	}
	if err := s.db.Model(&PayOrder{}).Where("id = ?", order.Order.ID).Update("status", orderExpired).Error; err != nil {
		t.Fatal(err)
	}

	fulfilled := postJSON(t, h, "/api/admin/billing/orders/"+order.Order.OutTradeNo+"/fulfill", map[string]any{}, admin, 200)
	var paid PayOrder
	if err := json.Unmarshal(fulfilled.Body.Bytes(), &paid); err != nil || paid.Status != orderFulfilled || !strings.HasPrefix(paid.ProviderTradeNo, "manual:") {
		t.Fatalf("manual fulfill: %s %v", fulfilled.Body, err)
	}
	postJSON(t, h, "/api/admin/billing/orders/"+order.Order.OutTradeNo+"/fulfill", map[string]any{"trade_no": "again"}, admin, 200)
	var n int64
	s.db.Model(&Entitlement{}).Where("order_id = ?", order.Order.ID).Count(&n)
	if n != 1 {
		t.Fatalf("manual fulfill double-granted %d entitlements", n)
	}

	failed := PayOrder{OutTradeNo: "UXFAIL", UID: 41, ProductID: product.ID, ChannelID: channel.ID, Status: orderFailed,
		OriginalAmount: 900, PayableAmount: 900, Currency: "CNY", ProductName: "补单包", ProductKind: productPack,
		Snapshot: snapshotProduct(product), ExpiresAt: order.Order.ExpiresAt}
	if err := s.db.Create(&failed).Error; err != nil {
		t.Fatal(err)
	}
	postJSON(t, h, "/api/admin/billing/orders/UXFAIL/fulfill", map[string]any{"note": "ops-ticket"}, admin, 200)
	if err := s.db.Where("out_trade_no = ?", "UXFAIL").First(&failed).Error; err != nil || failed.Status != orderFulfilled || failed.ProviderTradeNo != "ops-ticket" {
		t.Fatalf("failed order was not manually fulfilled: %+v %v", failed, err)
	}

	deleteJSON(t, h, "/api/admin/billing/orders/"+order.Order.OutTradeNo, admin, 200)
	var gone int64
	s.db.Model(&PayOrder{}).Where("out_trade_no = ?", order.Order.OutTradeNo).Count(&gone)
	if gone != 0 {
		t.Fatal("order record was not deleted")
	}
	s.db.Model(&Entitlement{}).Where("order_id = ?", order.Order.ID).Count(&n)
	if n != 1 {
		t.Fatal("deleting a fulfilled order revoked the entitlement")
	}
	var fulfillEv, deleteEv Event
	if err := s.db.Where("action = ?", "billing_order_manual_fulfill").First(&fulfillEv).Error; err != nil {
		t.Fatal("missing manual fulfill audit", err)
	}
	if err := s.db.Where("action = ?", "billing_order_delete").First(&deleteEv).Error; err != nil {
		t.Fatal("missing order delete audit", err)
	}
}

func TestAdminBillingMutationsRequireAdmin(t *testing.T) {
	_, h, cookie := billingFixture(t)
	deleteJSON(t, h, "/api/admin/billing/products/1", cookie, 401)
	deleteJSON(t, h, "/api/admin/billing/channels/1", nil, 401)
	postJSON(t, h, "/api/admin/billing/orders/UX/fulfill", map[string]any{}, cookie, 401)
}
