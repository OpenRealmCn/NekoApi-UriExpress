package express

import (
	"context"
	"crypto/md5"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

type PaymentProvider interface {
	CheckoutURL(ctx context.Context, channel PayChannel, order PayOrder, notifyURL, returnURL, clientIP string) (string, error)
	VerifyNotify(channel PayChannel, values url.Values) error
	QueryPaid(ctx context.Context, channel PayChannel, outTradeNo string) (paid bool, tradeNo string, amountCents int64, err error)
}

type epayProvider struct {
	client *http.Client
}

func newEPay() PaymentProvider {
	return &epayProvider{client: &http.Client{Timeout: 8 * time.Second}}
}

func epaySign(values url.Values, secret string) string {
	keys := make([]string, 0, len(values))
	for key, items := range values {
		if key == "sign" || key == "sign_type" || len(items) == 0 || items[0] == "" {
			continue
		}
		keys = append(keys, key)
	}
	sort.Strings(keys)
	var b strings.Builder
	for i, key := range keys {
		if i > 0 {
			b.WriteByte('&')
		}
		b.WriteString(key)
		b.WriteByte('=')
		b.WriteString(values.Get(key))
	}
	b.WriteString(secret)
	sum := md5.Sum([]byte(b.String()))
	return hex.EncodeToString(sum[:])
}

func epayVerify(values url.Values, secret string) bool {
	got := strings.ToLower(strings.TrimSpace(values.Get("sign")))
	if got == "" || secret == "" {
		return false
	}
	want := epaySign(values, secret)
	return subtle.ConstantTimeCompare([]byte(got), []byte(want)) == 1
}

func checkoutValues(channel PayChannel, order PayOrder, notifyURL, returnURL, clientIP string) url.Values {
	values := url.Values{}
	values.Set("pid", channel.PID)
	if payType, ok := checkoutPayType(channel); ok {
		values.Set("type", payType)
	}
	values.Set("out_trade_no", order.OutTradeNo)
	values.Set("notify_url", notifyURL)
	values.Set("return_url", returnURL)
	values.Set("name", order.ProductName)
	values.Set("money", moneyYuan(order.PayableAmount))
	if clientIP != "" {
		values.Set("clientip", clientIP)
	}
	values.Set("sign", epaySign(values, channel.Secret))
	values.Set("sign_type", "MD5")
	return values
}

func checkoutPayType(channel PayChannel) (string, bool) {
	method := strings.TrimSpace(channel.Method)
	if method == "" {
		return "", false
	}
	// GMPay Edge rejects bare type=usdt. Omitting type opens the unified checkout
	// so the payer can choose any enabled asset and network. alipay and
	// asset.network values such as usdt.trc20 are passed through unchanged.
	if isGMPayEdge(channel) && strings.EqualFold(method, "usdt") {
		return "", false
	}
	return method, true
}

func useMAPI(channel PayChannel) bool {
	switch strings.ToLower(strings.TrimSpace(channel.CheckoutMode)) {
	case "mapi":
		return true
	case "submit":
		return false
	}
	base := strings.ToLower(channel.APIBase)
	return strings.Contains(base, "/payments/epay") || strings.Contains(base, "gmpay") || strings.Contains(base, "pay.openrealm.dev")
}

// isGMPayEdge reports whether this channel should speak GMPay Edge's EPay dialect:
// mapi.php checkout, signed api.php queries, and optional type omission for USDT.
func isGMPayEdge(channel PayChannel) bool {
	return useMAPI(channel)
}

func sanitizeProviderMsg(msg, secret string) string {
	msg = strings.TrimSpace(msg)
	if secret != "" {
		msg = strings.ReplaceAll(msg, secret, "[redacted]")
	}
	msg = strings.Map(func(r rune) rune {
		if r < 32 || r == 127 {
			return -1
		}
		return r
	}, msg)
	if utf8.RuneCountInString(msg) > 160 {
		msg = string([]rune(msg)[:160])
	}
	return msg
}

func mapiCheckoutError(status int, msg, secret, fallback string) error {
	msg = sanitizeProviderMsg(msg, secret)
	if msg == "" {
		return fmt.Errorf("%s: status %d", fallback, status)
	}
	return fmt.Errorf("%s: status %d: %s", fallback, status, msg)
}

func (p *epayProvider) CheckoutURL(ctx context.Context, channel PayChannel, order PayOrder, notifyURL, returnURL, clientIP string) (string, error) {
	values := checkoutValues(channel, order, notifyURL, returnURL, clientIP)
	base := strings.TrimRight(channel.APIBase, "/")
	if !useMAPI(channel) {
		return base + "/submit.php?" + values.Encode(), nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/mapi.php", strings.NewReader(values.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := p.client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", err
	}
	var out struct {
		Code   any    `json:"code"`
		PayURL string `json:"payurl"`
		Msg    string `json:"msg"`
	}
	if json.Unmarshal(body, &out) != nil {
		return "", mapiCheckoutError(resp.StatusCode, "", channel.Secret, "invalid mapi response")
	}
	if jsonNumber(out.Code) != 1 || strings.TrimSpace(out.PayURL) == "" {
		return "", mapiCheckoutError(resp.StatusCode, out.Msg, channel.Secret, "mapi checkout failed")
	}
	payURL := strings.TrimSpace(out.PayURL)
	if !strings.HasPrefix(payURL, "https://") && !strings.HasPrefix(payURL, "http://") {
		return "", mapiCheckoutError(resp.StatusCode, out.Msg, channel.Secret, "mapi payurl is invalid")
	}
	return payURL, nil
}

func (p *epayProvider) VerifyNotify(channel PayChannel, values url.Values) error {
	if values.Get("pid") != "" && values.Get("pid") != channel.PID {
		return errPaySign
	}
	if !epayVerify(values, channel.Secret) {
		return errPaySign
	}
	status := values.Get("trade_status")
	if status != "" && status != "TRADE_SUCCESS" && status != "TRADE_FINISHED" {
		return errors.New("payment not completed")
	}
	return nil
}

func (p *epayProvider) QueryPaid(ctx context.Context, channel PayChannel, outTradeNo string) (bool, string, int64, error) {
	q := url.Values{}
	q.Set("act", "order")
	q.Set("pid", channel.PID)
	q.Set("out_trade_no", outTradeNo)
	if isGMPayEdge(channel) {
		q.Set("sign", epaySign(q, channel.Secret))
		q.Set("sign_type", "MD5")
	} else {
		q.Set("key", channel.Secret)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(channel.APIBase, "/")+"/api.php?"+q.Encode(), nil)
	if err != nil {
		return false, "", 0, err
	}
	resp, err := p.client.Do(req)
	if err != nil {
		return false, "", 0, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return false, "", 0, err
	}
	var out struct {
		Code    any    `json:"code"`
		Status  any    `json:"status"`
		TradeNo string `json:"trade_no"`
		Money   string `json:"money"`
	}
	if json.Unmarshal(body, &out) != nil {
		return false, "", 0, errors.New("invalid provider response")
	}
	amount, err := parseYuan(out.Money)
	if err != nil {
		return false, "", 0, err
	}
	return jsonNumber(out.Code) == 1 && jsonNumber(out.Status) == 1, out.TradeNo, amount, nil
}

func jsonNumber(v any) int {
	switch n := v.(type) {
	case float64:
		return int(n)
	case string:
		if n == "1" {
			return 1
		}
	case json.Number:
		i, _ := n.Int64()
		return int(i)
	}
	return 0
}

func notifyValues(r *http.Request) url.Values {
	_ = r.ParseForm()
	values := url.Values{}
	for key, items := range r.Form {
		if len(items) > 0 {
			values.Set(key, items[0])
		}
	}
	for key, items := range r.URL.Query() {
		if values.Get(key) == "" && len(items) > 0 {
			values.Set(key, items[0])
		}
	}
	return values
}
