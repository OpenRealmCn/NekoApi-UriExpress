package express

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"image/png"
	"net/http"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
)

type Branding struct {
	Name         string `yaml:"name" json:"name"`
	Logo         string `yaml:"logo" json:"logo"`
	Announcement string `yaml:"announcement" json:"announcement"`
	Color        string `yaml:"color" json:"color"`
}

const logoPrefix = "data:image/png;base64,"

var brandColor = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

func (b Branding) validate() error {
	if strings.TrimSpace(b.Name) == "" || utf8.RuneCountInString(b.Name) > 32 || strings.IndexFunc(b.Name, unicode.IsControl) >= 0 {
		return errors.New("站点名称应为 1–32 个字符，不含换行。")
	}
	if utf8.RuneCountInString(b.Announcement) > 240 {
		return errors.New("公告不能超过 240 个字符。")
	}
	if !brandColor.MatchString(b.Color) {
		return errors.New("主题色应为六位十六进制色值，例如 #175cd3。")
	}
	if b.Logo == "" {
		return nil
	}
	data, ok := strings.CutPrefix(b.Logo, logoPrefix)
	if !ok || len(data) > base64.StdEncoding.EncodedLen(96<<10) {
		return errors.New("请上传处理后不超过 96 KB 的 PNG 标志。")
	}
	raw, err := base64.StdEncoding.DecodeString(data)
	if err == nil {
		if size, err := png.DecodeConfig(bytes.NewReader(raw)); err == nil && size.Width <= 256 && size.Height <= 256 {
			if _, err = png.Decode(bytes.NewReader(raw)); err == nil {
				return nil
			}
		}
	}
	return errors.New("标志图片无效，最大尺寸为 256 × 256 像素。")
}

// Send a versioned image URL over SSE rather than a full image on every update.
func (b Branding) public() (Branding, []byte) {
	if b.Logo == "" {
		return b, nil
	}
	image, _ := base64.StdEncoding.DecodeString(strings.TrimPrefix(b.Logo, logoPrefix))
	b.Logo = fmt.Sprintf("/api/branding/%x.png", sha256.Sum256(image))
	return b, image
}

func (s *Service) brandLogo(c *gin.Context) {
	cfg := s.active.Load()
	if len(cfg.logo) == 0 || c.Request.URL.Path != cfg.brand.Logo {
		c.Status(http.StatusNotFound)
		return
	}
	c.Header("Cache-Control", "public, max-age=31536000, immutable")
	c.Data(http.StatusOK, "image/png", cfg.logo)
}
