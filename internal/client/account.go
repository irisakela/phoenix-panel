package client

import (
	"context"
	"crypto/md5"
	"crypto/sha1"
	"database/sql"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/sylphiras/phoenix-panel/internal/api"
	"github.com/sylphiras/phoenix-panel/internal/crypto/hash"
	"github.com/sylphiras/phoenix-panel/internal/models"
	"github.com/sylphiras/phoenix-panel/internal/orderedmap"
	"github.com/sylphiras/phoenix-panel/internal/privacy"
	"github.com/sylphiras/phoenix-panel/internal/session"
	"github.com/sylphiras/phoenix-panel/internal/sshkeys"
	"github.com/sylphiras/phoenix-panel/internal/totp"
)

//go:embed permissions.json
var permissionsJSON []byte

//go:embed activity_en.json
var activityJSON []byte

var activityStrings = func() map[string]string {
	m := map[string]string{}
	_ = json.Unmarshal(activityJSON, &m)
	return m
}()

func (h *Handler) permissions(w http.ResponseWriter, _ *http.Request) error {
	w.Header().Set("Content-Type", "application/json")
	_, err := w.Write(permissionsJSON)
	return err
}

type accountAttrs struct {
	ID        uint32  `json:"id"`
	Admin     bool    `json:"admin"`
	Username  string  `json:"username"`
	Email     string  `json:"email"`
	FirstName *string `json:"first_name"`
	LastName  *string `json:"last_name"`
	Language  string  `json:"language"`
}

func (h *Handler) account(w http.ResponseWriter, r *http.Request) error {
	u := user(r)
	api.WriteJSON(w, http.StatusOK, api.NewItem("user", accountAttrs{u.ID, u.RootAdmin, u.Username, u.Email, u.NameFirst, u.NameLast, u.Language}))
	return nil
}

func invalidPassword() error {
	return api.Display("InvalidPasswordProvidedException", "The password provided was invalid for this account.")
}

func (h *Handler) updateEmail(w http.ResponseWriter, r *http.Request) error {
	in, err := api.ReadInput(r)
	if err != nil {
		return err
	}
	u := user(r)
	// FormRequest::authorize() runs before validation.
	if !hash.Check(in.String("password"), u.Password) {
		return invalidPassword()
	}
	if err := h.validator().Validate(r.Context(), in, api.Rules{
		{Field: "email", Rules: fmt.Sprintf("required|email|between:1,191|unique:users,email,%d,id", u.ID)},
	}); err != nil {
		return err
	}
	key := "user:update-email:" + u.UUID
	if locked, _ := h.emailLimiter.TooMany(key); locked {
		return api.NewError(http.StatusTooManyRequests, "TooManyRequestsHttpException", "Your email address has been changed too many times today. Please try again later.")
	}
	email := in.String("email")
	if !strings.EqualFold(u.Email, email) {
		h.emailLimiter.Hit(key)
		if _, err := h.DB.ExecContext(r.Context(), "UPDATE users SET email = ?, updated_at = ? WHERE id = ?", email, time.Now(), u.ID); err != nil {
			return err
		}
		h.log(r, accountEvent(r, "user:account.email-changed").Property("old", u.Email).Property("new", email))
	}
	api.NoContent(w)
	return nil
}

func (h *Handler) updatePassword(w http.ResponseWriter, r *http.Request) error {
	in, err := api.ReadInput(r)
	if err != nil {
		return err
	}
	u := user(r)
	if !hash.Check(in.String("current_password"), u.Password) {
		return invalidPassword()
	}
	if err := h.validator().Validate(r.Context(), in, api.Rules{
		{Field: "password", Rules: "required|string|confirmed|min:8"},
	}); err != nil {
		return err
	}
	hashed, err := hash.Make(in.String("password"))
	if err != nil {
		return err
	}
	ctx := r.Context()
	if _, err := h.DB.ExecContext(ctx, "UPDATE users SET password = ?, updated_at = ? WHERE id = ?", hashed, time.Now(), u.ID); err != nil {
		return err
	}
	u.Password = hashed
	h.log(r, accountEvent(r, "user:account.password-changed"))
	if h.Revoke != nil {
		h.Revoke(context.WithoutCancel(ctx), u.ID)
	}
	// logoutOtherDevices(): other sessions and remember-me cookies stop
	// working; this browser stays signed in.
	if s := session.From(r); s != nil && s.UserID != nil {
		if err := s.Login(ctx, u, true); err != nil {
			return err
		}
		if err := h.Sessions.DestroyForUser(ctx, u.ID, s.ID); err != nil {
			return err
		}
	}
	api.NoContent(w)
	return nil
}

// --- Two-factor authentication ---

func badRequest(msg string) error {
	return api.NewError(http.StatusBadRequest, "BadRequestHttpException", msg)
}

func (h *Handler) twoFactorSetup(w http.ResponseWriter, r *http.Request) error {
	u := user(r)
	if u.UseTotp {
		return badRequest("Two-factor authentication is already enabled on this account.")
	}
	secret, err := totp.GenerateSecret(32)
	if err != nil {
		return err
	}
	enc, err := h.Enc.EncryptString(secret)
	if err != nil {
		return err
	}
	if _, err := h.DB.ExecContext(r.Context(), "UPDATE users SET totp_secret = ?, updated_at = ? WHERE id = ?", enc, time.Now(), u.ID); err != nil {
		return err
	}
	// TwoFactorSetupService encodes the company name twice.
	name := regexp.MustCompile(`\s`).ReplaceAllString(h.Settings.Get(r.Context(), "app:name"), "")
	company := rawURLEncode(url.QueryEscape(name))
	api.WriteJSON(w, http.StatusOK, map[string]any{"data": struct {
		ImageURLData string `json:"image_url_data"`
		Secret       string `json:"secret"`
	}{fmt.Sprintf("otpauth://totp/%s:%s?secret=%s&issuer=%s", company, rawURLEncode(u.Email), rawURLEncode(secret), company), secret}})
	return nil
}

// rawURLEncode is PHP's rawurlencode (RFC 3986).
func rawURLEncode(s string) string {
	return strings.ReplaceAll(url.QueryEscape(s), "+", "%20")
}

func (h *Handler) twoFactorEnable(w http.ResponseWriter, r *http.Request) error {
	in, err := api.ReadInput(r)
	if err != nil {
		return err
	}
	if err := h.validator().Validate(r.Context(), in, api.Rules{
		{Field: "code", Rules: "required|string|size:6"},
		{Field: "password", Rules: "required|string"},
	}); err != nil {
		return err
	}
	u := user(r)
	if !hash.Check(in.String("password"), u.Password) {
		return badRequest("The password provided was not valid.")
	}
	if u.TotpSecret == nil {
		return errors.New("two-factor secret has not been generated")
	}
	secret, err := h.Enc.DecryptString(*u.TotpSecret)
	if err != nil {
		return err
	}
	if _, ok := totp.VerifyNewer(secret, in.String("code"), nil, h.Cfg.TwoFactorWindow, time.Now()); !ok {
		return api.Display("TwoFactorAuthenticationTokenInvalid", "The provided two-factor authentication token was not valid.")
	}
	tokens := make([]string, 10)
	tx, err := h.DB.BeginTxx(r.Context(), nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck
	if _, err := tx.ExecContext(r.Context(), "DELETE FROM recovery_tokens WHERE user_id = ?", u.ID); err != nil {
		return err
	}
	now := time.Now()
	for i := range tokens {
		tokens[i] = hash.RandomString(10)
		hashed, err := hash.Make(tokens[i])
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(r.Context(), "INSERT INTO recovery_tokens (user_id, token, created_at) VALUES (?, ?, ?)", u.ID, hashed, now); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(r.Context(), "UPDATE users SET totp_authenticated_at = NULL, use_totp = 1, updated_at = ? WHERE id = ?", now, u.ID); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	h.log(r, accountEvent(r, "user:two-factor.create"))
	api.WriteJSON(w, http.StatusOK, struct {
		Object     string `json:"object"`
		Attributes struct {
			Tokens []string `json:"tokens"`
		} `json:"attributes"`
	}{Object: "recovery_tokens", Attributes: struct {
		Tokens []string `json:"tokens"`
	}{tokens}})
	return nil
}

func (h *Handler) twoFactorDisable(w http.ResponseWriter, r *http.Request) error {
	in, err := api.ReadInput(r)
	if err != nil {
		return err
	}
	u := user(r)
	if !hash.Check(in.String("password"), u.Password) {
		return badRequest("The password provided was not valid.")
	}
	now := time.Now()
	if _, err := h.DB.ExecContext(r.Context(), "UPDATE users SET totp_authenticated_at = ?, use_totp = 0, updated_at = ? WHERE id = ?", now, now, u.ID); err != nil {
		return err
	}
	h.log(r, accountEvent(r, "user:two-factor.delete"))
	api.NoContent(w)
	return nil
}

// --- API keys ---

type apiKeyAttrs struct {
	Identifier  *string         `json:"identifier"`
	Description *string         `json:"description"`
	AllowedIPs  json.RawMessage `json:"allowed_ips"`
	LastUsedAt  *string         `json:"last_used_at"`
	CreatedAt   *string         `json:"created_at"`
}

func apiKeyItem(k *models.APIKey) api.Item {
	ips := json.RawMessage("[]")
	if k.AllowedIPs != nil && json.Valid([]byte(*k.AllowedIPs)) {
		ips = json.RawMessage(*k.AllowedIPs)
	}
	return api.NewItem("api_key", apiKeyAttrs{k.Identifier, k.Memo, ips, api.AtomLocal(k.LastUsedAt), api.AtomLocal(k.CreatedAt)})
}

func (h *Handler) listAPIKeys(w http.ResponseWriter, r *http.Request) error {
	var keys []models.APIKey
	if err := h.DB.SelectContext(r.Context(), &keys, "SELECT * FROM api_keys WHERE user_id = ? AND key_type = ?", user(r).ID, models.APIKeyTypeAccount); err != nil {
		return err
	}
	list := api.List{Data: []api.Item{}}
	for i := range keys {
		list.Data = append(list.Data, apiKeyItem(&keys[i]))
	}
	api.WriteJSON(w, http.StatusOK, list)
	return nil
}

// validIPOrRange mirrors IPTools Range::parse()->valid() for the forms users
// enter: an address, a CIDR range, or a "first-last" range.
func validIPOrRange(s string) bool {
	// IPTools also accepts an address written as a number.
	if n, err := strconv.ParseUint(s, 10, 64); err == nil && n <= 0xffffffff {
		return true
	}
	if net.ParseIP(s) != nil {
		return true
	}
	if _, _, err := net.ParseCIDR(s); err == nil {
		return true
	}
	if a, b, ok := strings.Cut(s, "-"); ok {
		return net.ParseIP(strings.TrimSpace(a)) != nil && net.ParseIP(strings.TrimSpace(b)) != nil
	}
	if strings.Contains(s, "*") {
		return net.ParseIP(strings.ReplaceAll(s, "*", "0")) != nil
	}
	return false
}

func (h *Handler) storeAPIKey(w http.ResponseWriter, r *http.Request) error {
	in, err := api.ReadInput(r)
	if err != nil {
		return err
	}
	v := h.validator()
	err = v.Validate(r.Context(), in, api.Rules{
		{Field: "description", Rules: "required|nullable|string|max:500"},
		{Field: "allowed_ips", Rules: "nullable|array|max:50"},
		{Field: "allowed_ips.*", Rules: "string"},
	})
	// The withValidator() "after" hook adds its errors to the same response.
	var extra []api.ErrorObject
	var ips []any
	if list, ok := in["allowed_ips"].([]any); ok {
		for i, raw := range list {
			s := phpString(raw)
			ips = append(ips, raw)
			if !validIPOrRange(s) {
				extra = append(extra, api.ErrorObject{Code: "ValidationException", Status: "422",
					Detail: `"` + fmt.Sprint(phpString(raw)) + `" is not a valid IP address or CIDR range.`,
					Meta:   api.ValidationMeta{SourceField: "allowed_ips." + strconv.Itoa(i)}})
			}
		}
	}
	if err := api.MergeValidation(err, extra); err != nil {
		return err
	}
	u := user(r)
	ctx := r.Context()
	tx, err := h.DB.BeginTxx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck
	var n int
	if err := tx.GetContext(ctx, &n, "SELECT COUNT(*) FROM api_keys WHERE user_id = ? AND key_type = ? FOR UPDATE", u.ID, models.APIKeyTypeAccount); err != nil {
		return err
	}
	if n >= 25 {
		return api.Display("DisplayException", "You have reached the account limit for number of API keys.")
	}
	identifier := "ptlc_" + hash.RandomString(16-len("ptlc_"))
	plain := hash.RandomString(32)
	enc, err := h.Enc.EncryptString(plain)
	if err != nil {
		return err
	}
	if ips == nil {
		ips = []any{}
	}
	ipsJSON, _ := json.Marshal(ips)
	now := time.Now()
	res, err := tx.ExecContext(ctx, "INSERT INTO api_keys (user_id, key_type, identifier, token, memo, allowed_ips, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)",
		u.ID, models.APIKeyTypeAccount, identifier, enc, in.String("description"), string(ipsJSON), now, now)
	if err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	id, _ := res.LastInsertId()
	var k models.APIKey
	if err := h.DB.GetContext(ctx, &k, "SELECT * FROM api_keys WHERE id = ?", id); err != nil {
		return err
	}
	h.log(r, accountEvent(r, "user:api-key.create").Subject(models.MorphAPIKey, uint64(id)).Property("identifier", identifier))
	it := apiKeyItem(&k)
	it.Meta = map[string]any{"secret_token": plain}
	api.WriteJSON(w, http.StatusOK, it)
	return nil
}

// phpString renders a scalar the way PHP string interpolation would.
func phpString(v any) string {
	switch t := v.(type) {
	case nil:
		return ""
	case bool:
		if t {
			return "1"
		}
		return ""
	case string:
		return t
	default:
		return fmt.Sprint(t)
	}
}

func (h *Handler) deleteAPIKey(w http.ResponseWriter, r *http.Request) error {
	u := user(r)
	var k models.APIKey
	err := h.DB.GetContext(r.Context(), &k, "SELECT * FROM api_keys WHERE user_id = ? AND key_type = ? AND identifier = ? LIMIT 1",
		u.ID, models.APIKeyTypeAccount, chi.URLParam(r, "identifier"))
	if errors.Is(err, sql.ErrNoRows) {
		return api.ErrNotFound
	}
	if err != nil {
		return err
	}
	h.log(r, accountEvent(r, "user:api-key.delete").Property("identifier", *k.Identifier))
	if _, err := h.DB.ExecContext(r.Context(), "DELETE FROM api_keys WHERE id = ?", k.ID); err != nil {
		return err
	}
	api.NoContent(w)
	return nil
}

// --- SSH keys ---

type sshKeyAttrs struct {
	Name        string  `json:"name"`
	Fingerprint string  `json:"fingerprint"`
	PublicKey   string  `json:"public_key"`
	CreatedAt   *string `json:"created_at"`
}

func sshKeyItem(k *models.UserSSHKey) api.Item {
	return api.NewItem("ssh_key", sshKeyAttrs{k.Name, k.Fingerprint, k.PublicKey, api.AtomLocal(k.CreatedAt)})
}

func (h *Handler) listSSHKeys(w http.ResponseWriter, r *http.Request) error {
	var keys []models.UserSSHKey
	if err := h.DB.SelectContext(r.Context(), &keys, "SELECT * FROM user_ssh_keys WHERE user_id = ? AND deleted_at IS NULL", user(r).ID); err != nil {
		return err
	}
	list := api.List{Data: []api.Item{}}
	for i := range keys {
		list.Data = append(list.Data, sshKeyItem(&keys[i]))
	}
	api.WriteJSON(w, http.StatusOK, list)
	return nil
}

func (h *Handler) storeSSHKey(w http.ResponseWriter, r *http.Request) error {
	in, err := api.ReadInput(r)
	if err != nil {
		return err
	}
	verr := h.validator().Validate(r.Context(), in, api.Rules{
		{Field: "name", Rules: "required|string"},
		{Field: "public_key", Rules: fmt.Sprintf("required|string|max:%d", sshkeys.MaxLength)},
	})
	u := user(r)
	var extra []api.ErrorObject
	var key *sshkeys.Key
	addErr := func(msg string) {
		extra = append(extra, api.ErrorObject{Code: "ValidationException", Status: "422", Detail: msg,
			Meta: api.ValidationMeta{SourceField: "public_key"}})
	}
	// The "after" hook (StoreSSHKeyRequest::withValidator).
	if raw, ok := in["public_key"].(string); ok {
		k, err := sshkeys.Parse(raw)
		if err != nil {
			addErr(err.Error())
		} else {
			key = k
			var n int
			if err := h.DB.GetContext(r.Context(), &n, "SELECT COUNT(*) FROM user_ssh_keys WHERE user_id = ? AND fingerprint = ? AND deleted_at IS NULL", u.ID, k.Fingerprint); err != nil {
				return err
			}
			if n > 0 {
				addErr("The public key provided already exists on your account.")
			}
		}
	}
	if err := api.MergeValidation(verr, extra); err != nil {
		return err
	}
	now := time.Now()
	res, err := h.DB.ExecContext(r.Context(), "INSERT INTO user_ssh_keys (user_id, name, public_key, fingerprint, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?)",
		u.ID, in.String("name"), key.PEM, key.Fingerprint, now, now)
	if err != nil {
		return err
	}
	id, _ := res.LastInsertId()
	var k models.UserSSHKey
	if err := h.DB.GetContext(r.Context(), &k, "SELECT * FROM user_ssh_keys WHERE id = ?", id); err != nil {
		return err
	}
	h.log(r, accountEvent(r, "user:ssh-key.create").Subject(models.MorphSSHKey, uint64(id)).Property("fingerprint", key.Fingerprint))
	api.WriteJSON(w, http.StatusOK, sshKeyItem(&k))
	return nil
}

func (h *Handler) deleteSSHKey(w http.ResponseWriter, r *http.Request) error {
	in, err := api.ReadInput(r)
	if err != nil {
		return err
	}
	if err := h.validator().Validate(r.Context(), in, api.Rules{{Field: "fingerprint", Rules: "required|string"}}); err != nil {
		return err
	}
	u := user(r)
	var k models.UserSSHKey
	err = h.DB.GetContext(r.Context(), &k, "SELECT * FROM user_ssh_keys WHERE user_id = ? AND fingerprint = ? AND deleted_at IS NULL LIMIT 1", u.ID, in.String("fingerprint"))
	if err == nil {
		now := time.Now()
		if _, err := h.DB.ExecContext(r.Context(), "UPDATE user_ssh_keys SET deleted_at = ?, updated_at = ? WHERE id = ?", now, now, k.ID); err != nil {
			return err
		}
		h.log(r, accountEvent(r, "user:ssh-key.delete").Subject(models.MorphSSHKey, uint64(k.ID)).Property("fingerprint", k.Fingerprint))
	} else if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	api.NoContent(w)
	return nil
}

// --- Activity ---

type activityAttrs struct {
	ID                    string          `json:"id"`
	Batch                 *string         `json:"batch"`
	Event                 string          `json:"event"`
	IsAPI                 bool            `json:"is_api"`
	IP                    *string         `json:"ip"`
	Description           *string         `json:"description"`
	Properties            *orderedmap.Map `json:"properties"`
	HasAdditionalMetadata bool            `json:"has_additional_metadata"`
	Timestamp             *string         `json:"timestamp"`
}

type userAttrs struct {
	UUID       string  `json:"uuid"`
	Identifier string  `json:"identifier"`
	Username   string  `json:"username"`
	Email      string  `json:"email"`
	Image      string  `json:"image"`
	TwoFactor  bool    `json:"2fa_enabled"`
	CreatedAt  *string `json:"created_at"`
}

func userItem(u *models.User) api.Item {
	return api.NewItem("user", userAttrs{u.UUID, models.Identifier("user", u.UUID), u.Username, u.Email,
		"https://gravatar.com/avatar/" + md5Hex(strings.ToLower(u.Email)), u.UseTotp, api.AtomLocal(u.CreatedAt)})
}

var placeholderRe = regexp.MustCompile(`:([\w.-]+\w)(?:[^\w:]?|$)`)

// activityItem is ActivityLogTransformer.
func (h *Handler) activityItem(ctx context.Context, viewer *models.User, l *models.ActivityLog, inc api.Includes, actors map[uint64]*models.User) (api.Item, error) {
	var actor *models.User
	if l.ActorType != nil && *l.ActorType == models.MorphUser && l.ActorID != nil {
		actor = actors[*l.ActorID]
		if actor == nil {
			var u models.User
			err := h.DB.GetContext(ctx, &u, "SELECT * FROM users WHERE id = ?", *l.ActorID)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return api.Item{}, err
			}
			if err == nil {
				actor = &u
			}
			actors[*l.ActorID] = actor
		}
	}
	actorIsViewer := actor != nil && actor.ID == viewer.ID
	hideIP := privacy.HideIPsFor(ctx, h.Settings, viewer)
	sum := sha1.Sum([]byte(strconv.FormatUint(l.ID, 10)))

	props := orderedmap.New()
	props.Object = true
	var decoded *orderedmap.Map
	if len(l.Properties) > 0 {
		if v, err := orderedmap.Decode(l.Properties); err == nil {
			decoded, _ = v.(*orderedmap.Map)
		}
	}
	hasMeta := false
	if decoded != nil && decoded.Len() > 0 {
		var counts []string
		for _, k := range decoded.Keys() {
			v, _ := decoded.Get(k)
			switch t := v.(type) {
			case []any:
				props.Set(k, v)
				props.Set(k+"_count", len(t))
				counts = append(counts, k+"_count")
			case *orderedmap.Map:
				props.Set(k, v)
				props.Set(k+"_count", t.Len())
				counts = append(counts, k+"_count")
			default:
				if k == "ip" && !actorIsViewer {
					props.Set(k, "[hidden]")
					continue
				}
				if s, ok := v.(string); ok && k == "directory" {
					v = strings.ReplaceAll("/"+strings.Trim(s, "/")+"/", "//", "/")
				}
				if s, ok := v.(string); ok && hideIP {
					v = privacy.Text(s, true)
				}
				props.Set(k, v)
			}
		}
		if len(counts) == 1 {
			c, _ := props.Get(counts[0])
			props = withoutKey(props, counts[0])
			props.Set("count", c)
		}
		// Keys used by the event's translation are not "additional".
		str, ok := activityStrings[strings.ReplaceAll(l.Event, ":", ".")]
		if !ok {
			str = "activity." + strings.ReplaceAll(l.Event, ":", ".")
		}
		exclude := map[string]bool{"ip": true, "useragent": true, "using_sftp": true}
		for _, m := range placeholderRe.FindAllStringSubmatch(str, -1) {
			exclude[m[1]] = true
		}
		for _, k := range decoded.Keys() {
			if !exclude[k] {
				hasMeta = true
				break
			}
		}
	}
	var ip *string
	if actorIsViewer || viewer.RootAdmin {
		ip = privacy.IPPtr(&l.IP, hideIP)
	}
	ts := l.Timestamp
	it := api.NewItem("activity_log", activityAttrs{
		ID: hex.EncodeToString(sum[:]), Batch: l.Batch, Event: l.Event, IsAPI: l.APIKeyID != nil, IP: ip,
		Description: l.Description, Properties: props, HasAdditionalMetadata: hasMeta, Timestamp: api.AtomLocal(&ts),
	})
	if inc.Has("actor") {
		if actor == nil {
			it.With("actor", api.Null{})
		} else {
			it.With("actor", userItem(actor))
		}
	}
	return it, nil
}

func withoutKey(m *orderedmap.Map, key string) *orderedmap.Map {
	out := orderedmap.New()
	out.Object = m.Object
	for _, k := range m.Keys() {
		if k != key {
			v, _ := m.Get(k)
			out.Set(k, v)
		}
	}
	return out
}

// activityPage lists activity for a subject (user or server), the way the
// account and server activity endpoints do.
func (h *Handler) activityPage(w http.ResponseWriter, r *http.Request, subjectType string, subjectID uint64, extraWhere string, extraArgs ...any) error {
	lq, err := api.ParseListQuery(r, api.ListOptions{
		Filters:        []api.Filter{{Name: "event", Column: "activity_logs.event", Kind: api.FilterPartial}},
		Sorts:          []api.Sort{{Name: "timestamp", Column: "activity_logs.timestamp"}},
		DefaultPerPage: 25,
	})
	if err != nil {
		return err
	}
	lq.PerPage = activityPerPage(r.URL.Query().Get("per_page"))
	where := "activity_log_subjects.subject_id = ? AND activity_log_subjects.subject_type = ? AND activity_logs.event NOT IN ('server:file.upload')" + extraWhere
	args := append([]any{subjectID, subjectType}, extraArgs...)
	if w := strings.TrimPrefix(lq.WhereSQL(), " WHERE "); w != "" {
		where += " AND " + w
		args = append(args, lq.Args...)
	}
	from := " FROM activity_logs INNER JOIN activity_log_subjects ON activity_logs.id = activity_log_subjects.activity_log_id WHERE " + where
	var total int
	if err := h.DB.GetContext(r.Context(), &total, "SELECT COUNT(*)"+from, args...); err != nil {
		return err
	}
	// The same select list and ORDER BY as Laravel's morphToMany query, so
	// MySQL breaks timestamp ties the same way.
	var pivoted []struct {
		models.ActivityLog
		PivotSubjectID     uint64 `db:"pivot_subject_id"`
		PivotActivityLogID uint64 `db:"pivot_activity_log_id"`
		PivotSubjectType   string `db:"pivot_subject_type"`
	}
	order := strings.ReplaceAll(lq.OrderSQL(""), "activity_logs.timestamp", "`timestamp`")
	if err := h.DB.SelectContext(r.Context(), &pivoted, "SELECT activity_logs.*, activity_log_subjects.subject_id AS pivot_subject_id, activity_log_subjects.activity_log_id AS pivot_activity_log_id, activity_log_subjects.subject_type AS pivot_subject_type"+from+order+lq.LimitSQL(), args...); err != nil {
		return err
	}
	rows := make([]models.ActivityLog, len(pivoted))
	for i := range pivoted {
		rows[i] = pivoted[i].ActivityLog
	}
	viewer := user(r)
	inc := api.ParseIncludes(r.URL.Query().Get("include"))
	actors := map[uint64]*models.User{}
	list := api.List{Data: []api.Item{}}
	for i := range rows {
		it, err := h.activityItem(r.Context(), viewer, &rows[i], inc, actors)
		if err != nil {
			return err
		}
		list.Data = append(list.Data, it)
	}
	list.Meta = api.PaginationWithQuery(r, total, len(rows), lq.Page, lq.PerPage)
	api.WriteJSON(w, http.StatusOK, list)
	return nil
}

// activityPerPage is min($request->query('per_page', 25), 100).
func activityPerPage(raw string) int {
	if raw == "" {
		return 25
	}
	n, err := strconv.Atoi(raw)
	if err != nil {
		return 15
	}
	if n > 100 {
		n = 100
	}
	if n < 1 {
		return 15
	}
	return n
}

func (h *Handler) accountActivity(w http.ResponseWriter, r *http.Request) error {
	return h.activityPage(w, r, models.MorphUser, uint64(user(r).ID), "")
}

func md5Hex(s string) string {
	sum := md5.Sum([]byte(s))
	return hex.EncodeToString(sum[:])
}
