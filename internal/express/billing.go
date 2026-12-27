package express

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	productSubscription = "subscription"
	productPack         = "pack"
	orderPending        = "pending"
	orderPaid           = "paid"
	orderFulfilled      = "fulfilled"
	orderExpired        = "expired"
	orderFailed         = "failed"
	gbBytes             = int64(1 << 30)
)

type Product struct {
	ID           uint64    `json:"id"`
	Kind         string    `gorm:"size:16;not null;index" json:"kind"`
	Name         string    `gorm:"size:64;not null" json:"name"`
	Description  string    `gorm:"size:512" json:"description"`
	Badge        string    `gorm:"size:32" json:"badge"`
	Highlight    bool      `json:"highlight"`
	Enabled      bool      `gorm:"not null;index" json:"enabled"`
	Sort         int       `gorm:"not null;default:0;index" json:"sort"`
	PriceCents   int64     `gorm:"not null" json:"price_cents"`
	Currency     string    `gorm:"size:8;not null;default:CNY" json:"currency"`
	ValidityDays int       `json:"validity_days"`
	TrafficBytes int64     `json:"traffic_bytes"`
	ExtraDaily   int64     `json:"extra_daily"`
	ExtraTotal   int64     `json:"extra_total"`
	BoostRPM     int       `json:"boost_rpm"`
	BoostLinks   int       `json:"boost_links"`
	BoostCustom  int       `json:"boost_custom"`
	Rank         int       `gorm:"column:tier_rank;not null;default:0;index" json:"rank"`
	VIPDiscount  bool      `gorm:"not null" json:"vip_discount"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
}

type PayChannel struct {
	ID             uint64         `json:"id"`
	Name           string         `gorm:"size:64;not null" json:"name"`
	APIBase        string         `gorm:"size:255;not null" json:"api_base"`
	PID            string         `gorm:"size:64;not null" json:"pid"`
	Secret         string         `gorm:"size:255;not null" json:"secret,omitempty"`
	SecretSet      bool           `gorm:"-" json:"secret_set"`
	Method         string         `gorm:"size:64;not null" json:"method"`
	Icon           string         `gorm:"size:255" json:"icon"`
	Label          string         `gorm:"size:32" json:"label"`
	Enabled        bool           `gorm:"not null;index" json:"enabled"`
	Sort           int            `gorm:"not null;default:0;index" json:"sort"`
	TimeoutMinutes int            `gorm:"not null;default:0" json:"timeout_minutes"`
	CheckoutMode   string         `gorm:"size:16;not null;default:auto" json:"checkout_mode"`
	CreatedAt      time.Time      `json:"created_at"`
	UpdatedAt      time.Time      `json:"updated_at"`
	DeletedAt      gorm.DeletedAt `gorm:"index" json:"-"`
}

type PayOrder struct {
	ID                uint64         `json:"id"`
	OutTradeNo        string         `gorm:"size:64;not null;uniqueIndex" json:"out_trade_no"`
	UID               int64          `gorm:"not null;index" json:"uid"`
	ProductID         uint64         `gorm:"not null;index" json:"product_id"`
	ChannelID         uint64         `gorm:"not null;index" json:"channel_id"`
	Status            string         `gorm:"size:16;not null;index" json:"status"`
	OriginalAmount    int64          `gorm:"not null" json:"original_amount"`
	VIPLevel          int            `gorm:"not null" json:"vip_level"`
	DiscountRate      int            `gorm:"not null" json:"discount_rate"`
	VIPDiscountRate   int            `gorm:"not null;default:0" json:"vip_discount_rate"`
	UpgradeCredit     int64          `gorm:"not null;default:0" json:"upgrade_credit"`
	FromEntitlementID uint64         `gorm:"not null;default:0" json:"from_entitlement_id"`
	UpgradeFallback   bool           `gorm:"not null;default:false" json:"upgrade_fallback"`
	PayableAmount     int64          `gorm:"not null" json:"payable_amount"`
	Currency          string         `gorm:"size:8;not null" json:"currency"`
	ProviderTradeNo   string         `gorm:"size:64" json:"provider_trade_no"`
	ProductName       string         `gorm:"size:64" json:"product_name"`
	ProductKind       string         `gorm:"size:16" json:"product_kind"`
	Snapshot          string         `gorm:"type:text" json:"-"`
	CreatedAt         time.Time      `json:"created_at"`
	PaidAt            *time.Time     `json:"paid_at"`
	FulfilledAt       *time.Time     `json:"fulfilled_at"`
	ExpiresAt         time.Time      `gorm:"index" json:"expires_at"`
	DeletedAt         gorm.DeletedAt `gorm:"index" json:"-"`
}

type Entitlement struct {
	ID           uint64     `json:"id"`
	UID          int64      `gorm:"not null;index" json:"uid"`
	ProductID    uint64     `json:"product_id"`
	OrderID      uint64     `gorm:"index" json:"order_id"`
	Kind         string     `gorm:"size:16;not null;index" json:"kind"`
	Name         string     `gorm:"size:64" json:"name"`
	StartsAt     time.Time  `json:"starts_at"`
	ExpiresAt    *time.Time `gorm:"index" json:"expires_at"`
	TrafficTotal int64      `json:"traffic_total"`
	TrafficUsed  int64      `json:"traffic_used"`
	ExtraDaily   int64      `json:"extra_daily"`
	DailyUsed    int64      `json:"daily_used"`
	DailyWindow  int64      `json:"-"`
	ExtraTotal   int64      `json:"extra_total"`
	TotalUsed    int64      `json:"total_used"`
	BoostRPM     int        `json:"boost_rpm"`
	BoostLinks   int        `json:"boost_links"`
	BoostCustom  int        `json:"boost_custom"`
	Rank         int        `gorm:"column:tier_rank;not null;default:0" json:"rank"`
	PaidAmount   int64      `gorm:"not null;default:0" json:"paid_amount"`
	PeriodDays   int        `json:"period_days"`
	Superseded   bool       `gorm:"not null;default:false;index" json:"superseded"`
	Revoked      bool       `gorm:"not null;default:false;index" json:"revoked"`
	CreatedAt    time.Time  `json:"created_at"`
	UpdatedAt    time.Time  `json:"updated_at"`
}

type TrafficReceipt struct {
	ID        uint64    `json:"id"`
	RequestID string    `gorm:"size:64;not null;uniqueIndex" json:"request_id"`
	UID       int64     `gorm:"not null;index" json:"uid"`
	Bytes     int64     `json:"bytes"`
	CreatedAt time.Time `json:"created_at"`
}

type TrafficUsage struct {
	UID       int64     `gorm:"primaryKey;autoIncrement:false" json:"uid"`
	BytesUsed int64     `json:"bytes_used"`
	FreeUsed  int64     `json:"free_used"`
	FreeDay   int64     `json:"-"`
	UpdatedAt time.Time `json:"updated_at"`
}

type BillingRow struct {
	ID               uint  `gorm:"primaryKey"`
	OrderTTLSeconds  int   `gorm:"not null;default:1800"`
	OrderTTLMinutes  int   `gorm:"not null;default:30"`
	MaxRequestBytes  int64 `gorm:"not null;default:0"`
	FreeTrafficBytes int64 `gorm:"not null;default:0"`
}

type BillingSettings struct {
	OrderTTLSeconds  int   `json:"order_ttl_seconds"`
	OrderTTLMinutes  int   `json:"order_ttl_minutes"`
	MaxRequestBytes  int64 `json:"max_request_bytes"`
	FreeTrafficBytes int64 `json:"free_traffic_bytes"`
}

type BoostView struct {
	Enabled          bool          `json:"enabled"`
	TrafficRemaining *int64        `json:"traffic_remaining"`
	TrafficUsed      int64         `json:"traffic_used"`
	FreeTraffic      int64         `json:"free_traffic_bytes"`
	FreeRemaining    *int64        `json:"free_remaining"`
	RequestRemaining int64         `json:"request_remaining"`
	BoostRPM         int           `json:"boost_rpm"`
	BoostLinks       int           `json:"boost_links"`
	BoostCustom      int           `json:"boost_custom"`
	ExpiresAt        *time.Time    `json:"expires_at"`
	Items            []Entitlement `json:"items"`
}

type Quote struct {
	OriginalAmount    int64  `json:"original_amount"`
	VIPLevel          int    `json:"vip_level"`
	DiscountRate      int    `json:"discount_rate"`
	VIPDiscountRate   int    `json:"vip_discount_rate"`
	UpgradeCredit     int64  `json:"upgrade_credit"`
	FromEntitlementID uint64 `json:"from_entitlement_id"`
	PayableAmount     int64  `json:"payable_amount"`
	UsedTraffic       int64  `json:"used_traffic"`
	UsedRequests      int64  `json:"used_requests"`
	NewTrafficRemain  int64  `json:"new_traffic_remain"`
	NewRequestRemain  int64  `json:"new_request_remain"`
}

var (
	errPayDisabled = errors.New("当前未开放加量购买。")
	errPayProduct  = errors.New("商品不存在或已下架。")
	errPayChannel  = errors.New("支付通道不可用。")
	errPayOrder    = errors.New("订单不存在。")
	errPayAmount   = errors.New("支付金额与订单不符。")
	errPaySign     = errors.New("支付通知签名无效。")
	errTraffic     = errors.New("加量流量已用尽。")
	errUpgradeBusy = errors.New("已有进行中的升级订单，请完成支付或等待订单关闭。")
)

func migrateBilling(db *gorm.DB) error {
	if err := db.AutoMigrate(&Product{}, &PayChannel{}, &PayOrder{}, &Entitlement{}, &TrafficReceipt{}, &TrafficUsage{}, &BillingRow{}); err != nil {
		return err
	}
	row := BillingRow{ID: 1, OrderTTLSeconds: 1800, OrderTTLMinutes: 30}
	return db.Clauses(clause.OnConflict{DoNothing: true}).Create(&row).Error
}

func (s *Service) billingSettings() BillingSettings {
	var row BillingRow
	if err := s.db.First(&row, 1).Error; err != nil {
		return BillingSettings{OrderTTLSeconds: 1800, OrderTTLMinutes: 30}
	}
	if row.OrderTTLMinutes < 1 {
		if row.OrderTTLSeconds >= 60 {
			row.OrderTTLMinutes = row.OrderTTLSeconds / 60
		} else {
			row.OrderTTLMinutes = 30
		}
	}
	row.OrderTTLSeconds = row.OrderTTLMinutes * 60
	return BillingSettings{OrderTTLSeconds: row.OrderTTLSeconds, OrderTTLMinutes: row.OrderTTLMinutes, MaxRequestBytes: row.MaxRequestBytes, FreeTrafficBytes: row.FreeTrafficBytes}
}

func (s *Service) orderTTL(channel PayChannel) time.Duration {
	minutes := s.billingSettings().OrderTTLMinutes
	if channel.TimeoutMinutes > 0 {
		minutes = channel.TimeoutMinutes
	}
	if minutes < 1 {
		minutes = 30
	}
	return time.Duration(minutes) * time.Minute
}

func (s *Service) billingEnabled() bool {
	var n int64
	s.db.Model(&PayChannel{}).Where("enabled = ?", true).Count(&n)
	return n > 0
}

// VIP quotes use the stored account usage. Sessions without a recorded usage
// value are billed at full price so a missing quota lookup cannot invent a tier.
func billingMember(a Account, cfg Config, now time.Time) *Membership {
	if a.Used == nil {
		return nil
	}
	return a.membership(cfg, now)
}

func quotePrice(original int64, vipLevel, discount int, apply bool) Quote {
	q := Quote{OriginalAmount: original, VIPLevel: vipLevel, DiscountRate: 0, VIPDiscountRate: 0, PayableAmount: original}
	if !apply || discount <= 0 || original <= 0 {
		return q
	}
	if discount > 99 {
		discount = 99
	}
	pay := (original*int64(100-discount) + 50) / 100
	if pay < 1 {
		pay = 1
	}
	q.DiscountRate, q.VIPDiscountRate, q.PayableAmount = discount, discount, pay
	return q
}

// Upgrade credit is the prorated remaining value of the amount actually paid
// for the active subscription. VIP discount applies to the target list price
// first; payable = max(0, discounted - credit). Unused old quota does not roll over.
func upgradeCredit(paid int64, starts time.Time, expires *time.Time, now time.Time) int64 {
	if paid <= 0 || expires == nil || !expires.After(now) {
		return 0
	}
	total := expires.Sub(starts)
	if total <= 0 {
		return 0
	}
	remain := expires.Sub(now)
	if remain <= 0 {
		return 0
	}
	return paid * remain.Milliseconds() / total.Milliseconds()
}

func applyUpgradeQuote(q Quote, credit int64, from uint64, usedTraffic, usedRequests, newTraffic, newRequests int64) Quote {
	q.UpgradeCredit = max(0, credit)
	q.FromEntitlementID = from
	q.UsedTraffic, q.UsedRequests = usedTraffic, usedRequests
	q.NewTrafficRemain = max(0, newTraffic-usedTraffic)
	q.NewRequestRemain = max(0, newRequests-usedRequests)
	q.PayableAmount = max(0, q.PayableAmount-q.UpgradeCredit)
	return q
}

func moneyYuan(cents int64) string {
	sign := ""
	if cents < 0 {
		sign, cents = "-", -cents
	}
	return fmt.Sprintf("%s%d.%02d", sign, cents/100, cents%100)
}

func parseYuan(raw string) (int64, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0, errors.New("empty amount")
	}
	neg := false
	if strings.HasPrefix(raw, "-") {
		neg, raw = true, raw[1:]
	}
	whole, frac, _ := strings.Cut(raw, ".")
	if whole == "" {
		whole = "0"
	}
	var n int64
	for _, c := range whole {
		if c < '0' || c > '9' {
			return 0, errors.New("invalid amount")
		}
		n = n*10 + int64(c-'0')
	}
	n *= 100
	switch len(frac) {
	case 0:
	case 1:
		if frac[0] < '0' || frac[0] > '9' {
			return 0, errors.New("invalid amount")
		}
		n += int64(frac[0]-'0') * 10
	case 2:
		if frac[0] < '0' || frac[0] > '9' || frac[1] < '0' || frac[1] > '9' {
			return 0, errors.New("invalid amount")
		}
		n += int64(frac[0]-'0')*10 + int64(frac[1]-'0')
	default:
		return 0, errors.New("invalid amount")
	}
	if neg {
		n = -n
	}
	return n, nil
}

func (p *Product) validate() error {
	p.Name, p.Description, p.Badge = strings.TrimSpace(p.Name), strings.TrimSpace(p.Description), strings.TrimSpace(p.Badge)
	p.Currency = strings.ToUpper(strings.TrimSpace(p.Currency))
	if p.Kind != productSubscription && p.Kind != productPack {
		return errors.New("商品类型应为订阅或加量包。")
	}
	if p.Name == "" || utf8.RuneCountInString(p.Name) > 32 {
		return errors.New("商品名称应为 1–32 字。")
	}
	if utf8.RuneCountInString(p.Description) > 240 || utf8.RuneCountInString(p.Badge) > 16 {
		return errors.New("描述最多 240 字，角标最多 16 字。")
	}
	if p.PriceCents < 1 || p.PriceCents > 1e10 {
		return errors.New("价格应大于 0。")
	}
	if p.Currency == "" {
		p.Currency = "CNY"
	}
	if p.Currency != "CNY" && p.Currency != "USDT" && p.Currency != "USD" {
		return errors.New("货币仅支持 CNY、USD 或 USDT。")
	}
	if p.TrafficBytes < 0 || p.ExtraDaily < 0 || p.ExtraTotal < 0 || p.BoostRPM < 0 || p.BoostLinks < 0 || p.BoostCustom < 0 {
		return errors.New("加量额度不能为负数。")
	}
	if p.Kind == productSubscription {
		if p.ValidityDays < 1 || p.ValidityDays > 3660 {
			return errors.New("订阅有效期应为 1–3660 天。")
		}
	} else if p.ValidityDays < 0 || p.ValidityDays > 3660 {
		return errors.New("加量包有效期应为 0–3660 天，0 表示不过期。")
	}
	if p.TrafficBytes == 0 && p.ExtraDaily == 0 && p.ExtraTotal == 0 && p.BoostRPM == 0 && p.BoostLinks == 0 && p.BoostCustom == 0 {
		return errors.New("请至少配置一项加量权益。")
	}
	if p.Rank < 0 || p.Rank > 1000 {
		return errors.New("套餐档位应为 0–1000，数值更大表示可升级到的更高档。")
	}
	return nil
}

func (c *PayChannel) validate(requireSecret bool) error {
	c.Name, c.APIBase, c.PID = strings.TrimSpace(c.Name), strings.TrimRight(strings.TrimSpace(c.APIBase), "/"), strings.TrimSpace(c.PID)
	c.Method, c.Label, c.Icon = strings.ToLower(strings.TrimSpace(c.Method)), strings.TrimSpace(c.Label), strings.TrimSpace(c.Icon)
	if c.Name == "" || utf8.RuneCountInString(c.Name) > 32 {
		return errors.New("通道名称应为 1–32 字。")
	}
	if c.APIBase == "" || (!strings.HasPrefix(c.APIBase, "https://") && !strings.HasPrefix(c.APIBase, "http://127.0.0.1") && !strings.HasPrefix(c.APIBase, "http://localhost")) {
		return errors.New("支付接口地址须为 HTTPS，本机测试可用回环 HTTP。")
	}
	if c.PID == "" || len(c.PID) > 64 {
		return errors.New("请填写商户 PID。")
	}
	if requireSecret && (c.Secret == "" || len(c.Secret) > 255) {
		return errors.New("请填写商户密钥。")
	}
	if !validPayMethod(c.Method) {
		return errors.New("支付方式仅支持 alipay、wxpay、qqpay、usdt，或 asset.network 格式。")
	}
	if c.TimeoutMinutes < 0 || c.TimeoutMinutes > 10080 {
		return errors.New("通道超时须为 0–10080 分钟，0 表示跟随全局设置。")
	}
	c.CheckoutMode = strings.ToLower(strings.TrimSpace(c.CheckoutMode))
	if c.CheckoutMode == "" {
		c.CheckoutMode = "auto"
	}
	switch c.CheckoutMode {
	case "auto", "mapi", "submit":
	default:
		return errors.New("结账方式仅支持 auto、mapi 或 submit。")
	}
	return nil
}

var assetNetworkMethod = regexp.MustCompile(`^[a-z0-9_-]{2,20}\.[a-z0-9-]{2,32}$`)

func validPayMethod(method string) bool {
	switch method {
	case "alipay", "wxpay", "usdt", "qqpay":
		return true
	}
	return assetNetworkMethod.MatchString(method)
}

func snapshotProduct(p Product) string {
	raw, _ := json.Marshal(p)
	return string(raw)
}

func parseSnapshot(raw string) Product {
	var p Product
	_ = json.Unmarshal([]byte(raw), &p)
	return p
}

func maskChannel(c PayChannel) PayChannel {
	c.SecretSet = c.Secret != ""
	c.Secret = ""
	return c
}
