package express

import (
	"errors"
	"fmt"
	"slices"
)

// Keep paths fixed in the application. Administrators can select safe reads,
// never turn an arbitrary account or management endpoint into a public route.
var publicCatalog = []struct {
	Path  string `json:"path"`
	Label string `json:"label"`
}{
	{"/api/status", "站点状态"},
	{"/api/notice", "站点公告"},
	{"/api/about", "关于本站"},
	{"/api/home_page_content", "首页内容"},
	{"/api/user-agreement", "用户协议"},
	{"/api/privacy-policy", "隐私政策"},
	{"/api/uptime/status", "服务监控"},
	{"/api/user/groups", "公开分组"},
	{"/api/pricing", "模型价格"},
	{"/api/rankings", "排行榜"},
	{"/api/perf-metrics", "模型性能"},
	{"/api/perf-metrics/summary", "性能摘要"},
	{"/api/ratio_config", "倍率配置"},
}

type PublicEndpoints struct {
	Enabled       bool     `yaml:"enabled" json:"enabled"`
	RPM           int      `yaml:"rpm_per_ip" json:"rpm_per_ip"`
	CacheSeconds  int      `yaml:"cache_seconds" json:"cache_seconds"`
	BalanceExempt bool     `yaml:"balance_exempt" json:"balance_exempt"`
	Paths         []string `yaml:"paths" json:"paths"`
}

func defaultPublicEndpoints() PublicEndpoints {
	return PublicEndpoints{
		RPM: 60, CacheSeconds: 30, BalanceExempt: true,
		Paths: []string{"/api/status", "/api/notice", "/api/about", "/api/home_page_content",
			"/api/user-agreement", "/api/privacy-policy", "/api/uptime/status", "/api/user/groups", "/api/pricing"},
	}
}

func (p PublicEndpoints) validate() error {
	if p.RPM < 1 || p.RPM > 1000000 || p.CacheSeconds < 0 || p.CacheSeconds > 3600 {
		return errors.New("每个 IP 每分钟可查询 1–1,000,000 次，公开响应缓存时间为 0–3600 秒。")
	}
	if p.Enabled && len(p.Paths) == 0 {
		return errors.New("请至少选择一个免密钥访问的公开接口。")
	}
	for i, path := range p.Paths {
		found := false
		for _, item := range publicCatalog {
			if item.Path == path {
				found = true
				break
			}
		}
		if !found || slices.Contains(p.Paths[:i], path) {
			return fmt.Errorf("公开接口不在允许范围内或重复：%s", path)
		}
	}
	return nil
}

func (p PublicEndpoints) equal(other PublicEndpoints) bool {
	return p.Enabled == other.Enabled && p.RPM == other.RPM && p.CacheSeconds == other.CacheSeconds &&
		p.BalanceExempt == other.BalanceExempt && slices.Equal(p.Paths, other.Paths)
}

func (c Config) publicPaths() []string {
	if _, ok := c.enabledRule("/api"); ok && c.PublicEndpoints.Enabled {
		return c.PublicEndpoints.Paths
	}
	return []string{}
}
