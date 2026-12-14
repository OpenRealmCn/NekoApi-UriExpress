package express

import (
	_ "embed"
	"errors"
	"io"
	"net/url"
	"regexp"
	"strings"
	"text/template"
)

//go:embed gateway.conf.tmpl
var gatewayTemplate string

func RenderGateway(w io.Writer, c Config, secret string) error {
	u, err := url.Parse(c.AcceleratedURL)
	if err != nil || !regexp.MustCompile(`^[A-Za-z0-9_-]{32,128}$`).MatchString(secret) {
		return errors.New("invalid upstream host or gateway secret format")
	}
	if !originHost.MatchString(u.Host) && !(dockerOrigin.MatchString(c.InternalOrigin) && c.AcceleratedURL == c.InternalOrigin+"/v1") {
		return errors.New("invalid upstream host")
	}
	if strings.EqualFold(c.PublicURL, strings.TrimSuffix(c.AcceleratedURL, "/v1")) {
		return errors.New("accelerated_url must not point back to public_url")
	}
	port := u.Port()
	if port == "" {
		port = "443"
		if u.Scheme == "http" {
			port = "80"
		}
	}
	t, err := template.New("gateway").Parse(gatewayTemplate)
	if err != nil {
		return err
	}
	return t.Execute(w, map[string]string{"Secret": secret, "Hostname": u.Hostname(), "Port": port})
}
