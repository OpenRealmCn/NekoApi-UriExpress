package express

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"
)

var (
	errInvalid    = errors.New("密钥验证失败。请检查密钥是否完整，并确认密钥在有效期内且已启用。")
	errDenied     = errors.New("当前密钥没有访问权限。请在 New API 中检查账户状态和 IP 白名单。")
	errUnverified = errors.New("暂时无法确认密钥所属的账户。若为新密钥，请先使用该密钥在 New API 完成一次调用，再重新验证。")
	errNewAPI     = errors.New("暂时无法从 New API 获取账户信息，请稍后重试。")
	validKey      = regexp.MustCompile(`^sk-[a-zA-Z0-9_]{6,256}$`)
)

type Identity struct {
	UID             int64    `json:"uid"`
	Used            *int64   `json:"used,omitempty"`
	Expires         int64    `json:"expires,omitempty"`
	proof           string   // only returned by a live lookup; never serialized in the identity cache
	balance         *Balance // login snapshot, scoped to this key's session only
	activationModel string   // available only for an unused key with an empty log
}

type Balance struct {
	Token     *int64    `json:"token"`
	Unlimited bool      `json:"unlimited"`
	Account   *int64    `json:"account,omitempty"`
	CheckedAt time.Time `json:"checked_at"`
}

type NewAPI struct {
	origin string
	client *http.Client
}

func newAPI(c Config) *NewAPI {
	return &NewAPI{c.NewAPIURL, &http.Client{Timeout: c.Timeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}

// Only send a bearer credential to the configured origin, never to redirect targets.
func (n *NewAPI) get(ctx context.Context, path, key string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, n.origin+path, nil)
	if err != nil || strings.EqualFold(req.URL.Hostname(), "api.example.com") {
		return errNewAPI
	}
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Accept", "application/json")
	resp, err := n.client.Do(req)
	if err != nil {
		return errNewAPI
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case 401:
		return errInvalid
	case 403:
		return errDenied
	case 200:
		if out == nil {
			return nil
		}
		body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
		if err != nil || json.Unmarshal(body, out) != nil {
			return errNewAPI
		}
		return nil
	default:
		return errNewAPI
	}
}

func (n *NewAPI) Lookup(ctx context.Context, key string) (Identity, error) {
	var id Identity
	if !validKey.MatchString(key) {
		return id, errInvalid
	}
	var usage struct {
		Code    bool `json:"code"`
		Success bool `json:"success"`
		Data    *struct {
			UserID    int64  `json:"user_id"`
			TokenUsed *int64 `json:"total_used"`
			Available *int64 `json:"total_available"`
			Unlimited bool   `json:"unlimited_quota"`
			Expires   int64  `json:"expires_at"`
			UserQuota struct {
				TotalUsed *int64 `json:"total_used"`
				Available *int64 `json:"total_available"`
			} `json:"user_quota"`
		} `json:"data"`
	}
	if err := n.get(ctx, "/api/usage/token/", key, &usage); err != nil {
		return id, err
	}
	if (!usage.Code && !usage.Success) || usage.Data == nil {
		return id, errNewAPI
	}
	id = Identity{UID: usage.Data.UserID, Used: usage.Data.UserQuota.TotalUsed, Expires: usage.Data.Expires}
	if usage.Data.Available != nil || usage.Data.Unlimited || usage.Data.UserQuota.Available != nil {
		id.balance = &Balance{Token: usage.Data.Available, Unlimited: usage.Data.Unlimited, CheckedAt: time.Now().UTC()}
		if id.Used != nil {
			id.balance.Account = usage.Data.UserQuota.Available
		}
	}
	if id.Expires > 0 && id.Expires <= time.Now().Unix() {
		return Identity{}, errInvalid
	}
	if id.Used != nil && *id.Used < 0 {
		return Identity{}, errNewAPI
	}
	// Read-only usage and log endpoints may accept exhausted keys. The models
	// route runs New API's relay authorization without generating content.
	var models modelList
	var dest any
	unused := id.UID == 0 && usage.Data.TokenUsed != nil && *usage.Data.TokenUsed == 0
	if unused {
		dest = &models
	}
	if err := n.get(ctx, "/v1/models", key, dest); err != nil {
		return Identity{}, err
	}
	if id.UID > 0 {
		return id, nil
	}
	var logs struct {
		Success bool `json:"success"`
		Data    []struct {
			UID int64 `json:"user_id"`
		} `json:"data"`
	}
	if err := n.get(ctx, "/api/log/token", key, &logs); err != nil {
		return Identity{}, err
	}
	if !logs.Success {
		return Identity{}, errNewAPI
	}
	if unused && logs.Data != nil && len(logs.Data) == 0 {
		id.activationModel = models.chatModel()
		return id, errUnverified
	}
	for _, entry := range logs.Data {
		if entry.UID <= 0 || (id.UID != 0 && id.UID != entry.UID) {
			return Identity{}, errUnverified
		}
		id.UID = entry.UID
	}
	if id.UID <= 0 {
		return Identity{}, errUnverified
	}
	return id, nil
}

type modelList struct {
	Data []struct {
		ID    string   `json:"id"`
		Types []string `json:"supported_endpoint_types"`
	} `json:"data"`
}

var nonChat = regexp.MustCompile(`(?i)embed|rerank|image|dall-e|video|audio|tts|whisper|moderation|realtime|sora|search|transcri`)
var smallChat = regexp.MustCompile(`(?i)mini|nano|flash|lite|small|haiku`)

func (models modelList) chatModel() string {
	best, score := "", -1
	for _, model := range models.Data {
		if model.ID == "" || len(model.ID) > 160 || strings.ContainsAny(model.ID, "\r\n\t") || nonChat.MatchString(model.ID) {
			continue
		}
		rank := 0
		if len(model.Types) != 0 {
			if !slices.Contains(model.Types, "openai") {
				continue
			}
			rank += 2
		}
		if smallChat.MatchString(model.ID) {
			rank++
		}
		if rank > score || (rank == score && model.ID < best) {
			best, score = model.ID, rank
		}
	}
	return best
}

// Only this explicitly confirmed operation may generate a completion. The
// client does not follow redirects. Never retry a possibly billable POST.
func (n *NewAPI) sendHi(ctx context.Context, key, model string) error {
	body, err := json.Marshal(map[string]any{
		"model": model, "max_tokens": 1, "stream": false, "n": 1,
		"messages": []map[string]string{{"role": "user", "content": "hi"}},
	})
	if err != nil || model == "" || !validKey.MatchString(key) {
		return errNewAPI
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, n.origin+"/v1/chat/completions", bytes.NewReader(body))
	if err != nil || strings.EqualFold(req.URL.Hostname(), "api.example.com") {
		return errNewAPI
	}
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Content-Type", "application/json")
	resp, err := n.client.Do(req)
	if err != nil {
		return errNewAPI
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return errNewAPI
	}
	_, err = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	return err
}
