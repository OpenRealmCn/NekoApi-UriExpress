package express

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestGMPayCheckoutOmitsBareUSDTType(t *testing.T) {
	var got url.Values
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/mapi.php" || r.Method != http.MethodPost {
			t.Errorf("unexpected mapi request %s %s", r.Method, r.URL.Path)
		}
		_ = r.ParseForm()
		got = r.Form
		if r.Form.Get("type") != "" {
			t.Errorf("bare usdt type must be omitted, got %q", r.Form.Get("type"))
		}
		if _, present := r.Form["type"]; present {
			t.Errorf("type field must be absent from the signed form: %v", r.Form)
		}
		if r.Form.Get("sign_type") != "MD5" || !epayVerify(r.Form, "edge-secret") {
			t.Errorf("mapi signature rejected: %v", r.Form)
		}
		withoutType := cloneValues(r.Form)
		withoutType.Del("type")
		if epaySign(withoutType, "edge-secret") != r.Form.Get("sign") {
			t.Errorf("signature included type or other unexpected fields: %v", r.Form)
		}
		_, _ = w.Write([]byte(`{"code":1,"payurl":"https://pay.openrealm.dev/checkout/usdt"}`))
	}))
	defer server.Close()

	channel := PayChannel{APIBase: server.URL, PID: "1001", Secret: "edge-secret", Method: "usdt", CheckoutMode: "mapi"}
	order := PayOrder{OutTradeNo: "UXUSDT", ProductName: "Pro", PayableAmount: 1500}
	payURL, err := newEPay().CheckoutURL(t.Context(), channel, order, "https://fast.example/api/pay/notify", "https://fast.example/api/pay/return", "203.0.113.9")
	if err != nil || payURL != "https://pay.openrealm.dev/checkout/usdt" {
		t.Fatalf("mapi payurl: %q %v", payURL, err)
	}
	if got.Get("type") != "" || got.Get("out_trade_no") != "UXUSDT" {
		t.Fatalf("mapi form: %v", got)
	}

	classic := checkoutValues(PayChannel{APIBase: "https://pay.example", PID: "1001", Secret: "edge-secret", Method: "usdt", CheckoutMode: "submit"}, order, "https://n", "https://r", "")
	if classic.Get("type") != "usdt" || !epayVerify(classic, "edge-secret") {
		t.Fatalf("classic epay must still send type=usdt: %v", classic)
	}
}

func TestGMPayCheckoutPassesAssetNetworkType(t *testing.T) {
	var got url.Values
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		got = r.Form
		if r.Form.Get("type") != "usdt.trc20" {
			t.Errorf("expected type=usdt.trc20, got %q", r.Form.Get("type"))
		}
		if r.Form.Get("sign_type") != "MD5" || !epayVerify(r.Form, "edge-secret") {
			t.Errorf("mapi signature rejected: %v", r.Form)
		}
		_, _ = w.Write([]byte(`{"code":1,"payurl":"https://pay.openrealm.dev/checkout/trc20"}`))
	}))
	defer server.Close()

	channel := PayChannel{APIBase: server.URL + "/payments/epay", PID: "1001", Secret: "edge-secret", Method: "usdt.trc20", CheckoutMode: "auto"}
	if !isGMPayEdge(channel) {
		t.Fatal("GMPay Edge base should be detected")
	}
	order := PayOrder{OutTradeNo: "UXTRC", ProductName: "Pro", PayableAmount: 1500}
	payURL, err := newEPay().CheckoutURL(t.Context(), channel, order, "https://n", "https://r", "")
	if err != nil || payURL != "https://pay.openrealm.dev/checkout/trc20" {
		t.Fatalf("mapi payurl: %q %v", payURL, err)
	}
	if got.Get("type") != "usdt.trc20" {
		t.Fatalf("mapi form: %v", got)
	}

	alipay := checkoutValues(PayChannel{APIBase: "https://pay.openrealm.dev", PID: "1001", Secret: "edge-secret", Method: "alipay", CheckoutMode: "mapi"}, order, "https://n", "https://r", "")
	if alipay.Get("type") != "alipay" || !epayVerify(alipay, "edge-secret") {
		t.Fatalf("alipay type should pass through: %v", alipay)
	}
}

func TestGMPayQueryPaidSignsWithoutKey(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api.php" {
			t.Errorf("unexpected query path %s", r.URL.Path)
		}
		q := r.URL.Query()
		if q.Get("act") != "order" || q.Get("pid") != "1001" || q.Get("out_trade_no") != "UXQ" {
			t.Errorf("query params: %v", q)
		}
		if q.Get("key") != "" {
			t.Errorf("GMPay Edge query must not send raw key: %v", q)
		}
		if q.Get("sign_type") != "MD5" || q.Get("sign") == "" || !epayVerify(q, "edge-secret") {
			t.Errorf("GMPay Edge query signature rejected: %v", q)
		}
		_, _ = w.Write([]byte(`{"code":1,"status":1,"trade_no":"T-GMPAY","money":"15.00"}`))
	}))
	defer server.Close()

	paid, tradeNo, amount, err := newEPay().QueryPaid(t.Context(), PayChannel{
		APIBase: server.URL, PID: "1001", Secret: "edge-secret", Method: "usdt", CheckoutMode: "mapi",
	}, "UXQ")
	if err != nil || !paid || tradeNo != "T-GMPAY" || amount != 1500 {
		t.Fatalf("gmpay query: paid=%v trade=%s amount=%d err=%v", paid, tradeNo, amount, err)
	}
}

func TestClassicEPayQueryPaidStillSendsKey(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("key") != "classic-secret" {
			t.Errorf("classic epay query must send key: %v", q)
		}
		if q.Get("sign") != "" || q.Get("sign_type") != "" {
			t.Errorf("classic epay query should keep the key format: %v", q)
		}
		if q.Get("act") != "order" || q.Get("pid") != "2002" || q.Get("out_trade_no") != "UXC" {
			t.Errorf("query params: %v", q)
		}
		_, _ = w.Write([]byte(`{"code":1,"status":1,"trade_no":"T-CLASSIC","money":"8.00"}`))
	}))
	defer server.Close()

	paid, tradeNo, amount, err := newEPay().QueryPaid(t.Context(), PayChannel{
		APIBase: server.URL, PID: "2002", Secret: "classic-secret", Method: "alipay", CheckoutMode: "submit",
	}, "UXC")
	if err != nil || !paid || tradeNo != "T-CLASSIC" || amount != 800 {
		t.Fatalf("classic query: paid=%v trade=%s amount=%d err=%v", paid, tradeNo, amount, err)
	}
}

func TestMAPICheckoutErrorIncludesStatusAndMsg(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"code":-1,"msg":"invalid parameters"}`))
	}))
	defer server.Close()

	_, err := newEPay().CheckoutURL(t.Context(), PayChannel{
		APIBase: server.URL, PID: "1001", Secret: "edge-secret", Method: "usdt", CheckoutMode: "mapi",
	}, PayOrder{OutTradeNo: "UXERR", ProductName: "Pro", PayableAmount: 1500}, "https://n", "https://r", "")
	if err == nil {
		t.Fatal("expected mapi checkout failure")
	}
	if !strings.Contains(err.Error(), "status 400") || !strings.Contains(err.Error(), "invalid parameters") {
		t.Fatalf("checkout error missing upstream reason: %v", err)
	}
	if strings.Contains(err.Error(), "edge-secret") {
		t.Fatalf("checkout error leaked secret: %v", err)
	}
}

func TestFailedCheckoutMarksOrderFailed(t *testing.T) {
	s, h, cookie := billingFixture(t)
	s.pay = stubPay{checkoutErr: errors.New("mapi checkout failed: status 400: invalid parameters")}
	product := Product{Kind: productPack, Name: "失败包", Enabled: true, PriceCents: 1500, Currency: "CNY", ExtraTotal: 4, VIPDiscount: true}
	channel := PayChannel{Name: "GMPay", APIBase: "https://pay.openrealm.dev", PID: "1001", Secret: "secret-key", Method: "usdt", Enabled: true, CheckoutMode: "mapi"}
	if err := s.db.Create(&product).Error; err != nil {
		t.Fatal(err)
	}
	if err := s.db.Create(&channel).Error; err != nil {
		t.Fatal(err)
	}

	postJSON(t, h, "/api/user/orders", map[string]any{"product_id": product.ID, "channel_id": channel.ID}, cookie, 503)
	var orders []PayOrder
	if err := s.db.Where("uid = ?", 41).Find(&orders).Error; err != nil || len(orders) != 1 {
		t.Fatalf("expected one order after failed checkout: %+v %v", orders, err)
	}
	if orders[0].Status != orderFailed {
		t.Fatalf("failed checkout left order %s", orders[0].Status)
	}

	s.pay = stubPay{paid: true, amount: 1500}
	created := postJSON(t, h, "/api/user/orders", map[string]any{"product_id": product.ID, "channel_id": channel.ID}, cookie, 200)
	var next struct {
		Order PayOrder `json:"order"`
	}
	if err := json.Unmarshal(created.Body.Bytes(), &next); err != nil || next.Order.Status != orderPending {
		t.Fatalf("retry after failed checkout: %s %v", created.Body, err)
	}
}

func TestPayChannelAcceptsAssetNetworkAndQQPay(t *testing.T) {
	ok := []string{"alipay", "wxpay", "qqpay", "usdt", "usdt.trc20", "usdt.bep20"}
	for _, method := range ok {
		ch := PayChannel{Name: "通道", APIBase: "https://pay.example", PID: "1", Secret: "k", Method: method}
		if err := ch.validate(true); err != nil {
			t.Fatalf("method %s rejected: %v", method, err)
		}
	}
	bad := []string{"", "USDT!", "usdt.", ".trc20", "usdt.t", "a.b", "verylongassetnamexxxx.trc20"}
	for _, method := range bad {
		ch := PayChannel{Name: "通道", APIBase: "https://pay.example", PID: "1", Secret: "k", Method: method}
		if err := ch.validate(true); err == nil {
			t.Fatalf("method %s should be rejected", method)
		}
	}
}

func TestManualFulfillSoftDeletedExpiredOrder(t *testing.T) {
	s, h, cookie := billingFixture(t)
	admin := adminCookie(t, h)
	product := Product{Kind: productPack, Name: "软删补单包", Enabled: true, PriceCents: 900, Currency: "CNY", ExtraTotal: 5, VIPDiscount: true}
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
	if err := s.db.Model(&PayOrder{}).Where("id = ?", order.Order.ID).Updates(map[string]any{
		"status": orderExpired, "expires_at": time.Now().Add(-time.Minute),
	}).Error; err != nil {
		t.Fatal(err)
	}
	deleteJSON(t, h, "/api/admin/billing/orders/"+order.Order.OutTradeNo, admin, 200)
	fulfilled := postJSON(t, h, "/api/admin/billing/orders/"+order.Order.OutTradeNo+"/fulfill", map[string]any{"trade_no": "manual-soft"}, admin, 200)
	var paid PayOrder
	if err := json.Unmarshal(fulfilled.Body.Bytes(), &paid); err != nil || paid.Status != orderFulfilled || paid.ProviderTradeNo != "manual-soft" {
		t.Fatalf("manual fulfill of soft-deleted order: %s %v", fulfilled.Body, err)
	}
	var hidden PayOrder
	if err := s.db.Unscoped().Where("out_trade_no = ?", order.Order.OutTradeNo).First(&hidden).Error; err != nil || hidden.Status != orderFulfilled {
		t.Fatalf("soft-deleted order was not fulfilled: %+v %v", hidden, err)
	}
}

func cloneValues(values url.Values) url.Values {
	out := url.Values{}
	for key, items := range values {
		out[key] = append([]string{}, items...)
	}
	return out
}
