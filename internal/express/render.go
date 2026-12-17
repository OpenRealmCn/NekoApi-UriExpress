package express

import (
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"errors"
	"io"
	"net/url"
	"regexp"
	"strings"
	"text/template"
)

//go:embed gateway.conf.tmpl
var gatewayTemplate string

func peerToken(secret string) string {
	hash := sha256.Sum256([]byte("uriexpress:control:v1:" + secret))
	return hex.EncodeToString(hash[:])
}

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
	// The real upstream may be supplied by the admin panel after startup.
	// Do not start a background DNS resolver for the sample file's placeholder.
	host := u.Hostname()
	if c.usesExampleRelay() {
		host = ""
	}
	ingress, err := c.ingressPeers()
	if err != nil {
		return err
	}
	var candidates []string
	for _, item := range publicCatalog {
		candidates = append(candidates, regexp.QuoteMeta(item.Path))
	}
	return t.Execute(w, map[string]any{
		"Secret": secret, "Peer": peerToken(secret), "Ingress": ingress, "Hostname": host, "Port": port,
		"Route": routeID, "ModelEndpoints": modelEndpoints, "PublicReads": strings.Join(candidates, "|"),
	})
}
