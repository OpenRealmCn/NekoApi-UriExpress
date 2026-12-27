package express

import (
	"encoding/json"
	"errors"
	"io"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	driver "github.com/go-sql-driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// A random address always contains 32 hex characters. Custom names have a
// shorter, disjoint shape, and share a single unique index with random paths.
const customRoute = `[a-z0-9][a-z0-9-]{1,22}[a-z0-9]`
const routeID = `(?:[a-f0-9]{32}|` + customRoute + `)`

var customName = regexp.MustCompile(`^` + customRoute + `$`)

func validName(name string) bool {
	switch name {
	case "api", "admin", "assets", "internal", "dashboard", "docs", "healthz":
		return false
	}
	return customName.MatchString(name)
}

type Link struct {
	ID      uint64
	UID     int64  `gorm:"not null;index"`
	Route   string `gorm:"size:32;not null;uniqueIndex"`
	ResetAt *time.Time
}

func (l Link) custom() bool { return len(l.Route) != 32 }

type LinkView struct {
	Route     string     `json:"route"`
	Base      string     `json:"base_url"`
	Custom    bool       `json:"custom"`
	Active    bool       `json:"active"`
	NextReset *time.Time `json:"next_reset"`
}

// Apply current quotas in creation order. Keep paused paths reserved so a
// downgrade or a temporary change to a tier never reassigns an address.
func (cfg Config) linkViews(links []Link, m *Membership) []LinkView {
	out := make([]LinkView, 0, len(links))
	total, custom := 0, 0
	for _, link := range links {
		view := LinkView{Route: link.Route, Base: cfg.PublicURL + "/" + link.Route + "/", Custom: link.custom()}
		if m != nil && total < m.LinkLimit && (!view.Custom || custom < m.CustomLimit) {
			view.Active = true
			total++
			if view.Custom {
				custom++
			}
		}
		// If a downgrade leaves only an unusable custom address, allow
		// converting it to a random one immediately.
		if link.ResetAt != nil && !(view.Custom && m != nil && m.CustomLimit == 0) {
			next := link.ResetAt.Add(cfg.ResetCooldown)
			view.NextReset = &next
		}
		out = append(out, view)
	}
	return out
}

func accountLinks(db *gorm.DB, uid int64) ([]Link, error) {
	var links []Link
	err := db.Where("uid = ?", uid).Order("id").Find(&links).Error
	return links, err
}

var (
	errLinkLimit = errors.New("已达到当前等级的链接上限。请先删除不再使用的链接。")
	errNameLimit = errors.New("已达到当前等级的自定义前缀上限。")
	errNameTaken = errors.New("该前缀已被占用，请换一个名称。")
	errLastLink  = errors.New("请至少保留一条链接。若需更换地址，请选择重置。")
	errLinkGone  = errors.New("链接已变更，请刷新后重试。")
)

type linkInput struct {
	Route  string `json:"route"`
	Prefix string `json:"prefix"`
}

func saveLink(tx *gorm.DB, link *Link) error {
	err := tx.Save(link).Error
	var sqlErr *driver.MySQLError
	if errors.Is(err, gorm.ErrDuplicatedKey) || (errors.As(err, &sqlErr) && sqlErr.Number == 1062) ||
		(err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed: links.route")) {
		return errNameTaken
	}
	return err
}

func (s *Service) editLink(action string) gin.HandlerFunc {
	return func(c *gin.Context) {
		v := c.MustGet("session").(session)
		if !v.CanRead {
			fail(c, 403, "请使用有账户额度查询权限的密钥管理链接。")
			return
		}
		var in *linkInput
		decoder := json.NewDecoder(c.Request.Body)
		decoder.DisallowUnknownFields()
		if decoder.Decode(&in) != nil || in == nil || decoder.Decode(&struct{}{}) != io.EOF ||
			(action == "create" && in.Route != "") || (action == "delete" && (in.Route == "" || in.Prefix != "")) {
			fail(c, 400, "请选择要操作的链接。")
			return
		}
		if in.Prefix != "" && !validName(in.Prefix) {
			fail(c, 400, "前缀应为 3–24 位小写字母、数字或中划线，不能以中划线开头或结尾，也不能使用站点保留名称。")
			return
		}
		ctx := c.Request.Context()
		limited, err := s.over(ctx, "links:"+strconv.FormatInt(v.UID, 10), 30)
		if err != nil {
			problem(c, err)
			return
		}
		if limited {
			fail(c, 429, "操作过于频繁，请稍后再试。")
			return
		}
		s.policyMu.RLock()
		defer s.policyMu.RUnlock()
		cfg := s.active.Load().Config
		err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			var a Account
			if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&a, "uid = ?", v.UID).Error; err != nil {
				return err
			}
			if a.SessionVersion != v.Version {
				return errInvalid
			}
			now := time.Now()
			m := a.membership(cfg, now)
			if m == nil || a.Route == nil {
				return errDenied
			}
			if boost, err := s.boostOn(tx, a.UID, now); err == nil {
				m = applyBoost(m, boost)
			}
			links, err := accountLinks(tx, a.UID)
			if err != nil {
				return err
			}
			if action == "reset" && in.Route == "" {
				in.Route = *a.Route
			}
			index, custom := -1, 0
			for i, link := range links {
				if link.Route == in.Route {
					index = i
				} else if link.custom() {
					custom++
				}
			}
			if action != "create" && index < 0 {
				return errLinkGone
			}
			if action == "delete" {
				if len(links) <= 1 {
					return errLastLink
				}
				if err := tx.Delete(&links[index]).Error; err != nil {
					return err
				}
				links = append(links[:index], links[index+1:]...)
			} else {
				if action == "create" && len(links) >= m.LinkLimit {
					return errLinkLimit
				}
				if in.Prefix != "" && custom >= m.CustomLimit {
					return errNameLimit
				}
				link := Link{UID: a.UID}
				if action == "reset" {
					link = links[index]
					view := cfg.linkViews(links, m)[index]
					if view.NextReset != nil && now.Before(*view.NextReset) {
						return errReset
					}
					if link.Route == in.Prefix {
						return errNameTaken
					}
					link.ResetAt = &now
				}
				link.Route = in.Prefix
				if link.Route == "" {
					link.Route = token(16)
				}
				if err := saveLink(tx, &link); err != nil {
					return err
				}
				if index >= 0 {
					links[index] = link
				} else {
					links = append(links, link)
				}
			}
			// Invalidate in-flight checks on any link mutation without
			// expiring the user's session or resetting usage counters.
			if err := tx.Model(&a).Updates(map[string]any{"route": links[0].Route, "reset_at": links[0].ResetAt, "policy_version": a.PolicyVersion + 1}).Error; err != nil {
				return err
			}
			return tx.Create(&Event{UID: a.UID, Action: "link_" + action, Status: 200}).Error
		})
		if err != nil {
			problem(c, err)
			return
		}
		s.me(c)
	}
}
