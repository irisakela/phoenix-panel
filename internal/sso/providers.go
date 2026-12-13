// Package sso adds optional sign-in with Discord, Google and GitHub
// (OAuth 2.0 authorization code flow). Each provider is turned on and
// configured separately in the admin settings; linked accounts are kept in
// phoenix_user_sso so Pterodactyl's users table is never changed.
package sso

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// Provider describes one OAuth 2.0 identity provider.
type Provider struct {
	ID       string
	Name     string
	AuthURL  string
	TokenURL string
	UserURL  string
	Scopes   []string
	// extraAuth is added to the authorization URL.
	extraAuth url.Values
	// identity reads the user from the provider's API.
	identity func(ctx context.Context, c *http.Client, p *Provider, token string) (*Identity, error)
	// emailsURL is GitHub's list of verified addresses.
	emailsURL string
}

// Identity is the account the provider vouched for.
type Identity struct {
	ID            string
	Email         string
	EmailVerified bool
	Name          string
	Username      string
}

// Providers are the supported providers, in the order the login page
// shows them.
var Providers = []*Provider{
	{
		ID: "discord", Name: "Discord",
		AuthURL:  "https://discord.com/oauth2/authorize",
		TokenURL: "https://discord.com/api/oauth2/token",
		UserURL:  "https://discord.com/api/users/@me",
		Scopes:   []string{"identify", "email"},
		// "none" skips Discord's approval screen when the user already
		// approved the panel once.
		extraAuth: url.Values{"prompt": {"none"}},
		identity:  discordIdentity,
	},
	{
		ID: "google", Name: "Google",
		AuthURL:   "https://accounts.google.com/o/oauth2/v2/auth",
		TokenURL:  "https://oauth2.googleapis.com/token",
		UserURL:   "https://openidconnect.googleapis.com/v1/userinfo",
		Scopes:    []string{"openid", "email", "profile"},
		extraAuth: url.Values{"prompt": {"select_account"}},
		identity:  googleIdentity,
	},
	{
		ID: "github", Name: "GitHub",
		AuthURL:   "https://github.com/login/oauth/authorize",
		TokenURL:  "https://github.com/login/oauth/access_token",
		UserURL:   "https://api.github.com/user",
		emailsURL: "https://api.github.com/user/emails",
		Scopes:    []string{"read:user", "user:email"},
		identity:  githubIdentity,
	},
}

// Find returns a provider by id.
func Find(id string) *Provider {
	for _, p := range Providers {
		if p.ID == id {
			return p
		}
	}
	return nil
}

// AuthCodeURL is the URL the browser is sent to.
func (p *Provider) AuthCodeURL(clientID, redirectURI, state string) string {
	q := url.Values{
		"client_id":     {clientID},
		"redirect_uri":  {redirectURI},
		"response_type": {"code"},
		"scope":         {strings.Join(p.Scopes, " ")},
		"state":         {state},
	}
	for k, v := range p.extraAuth {
		q[k] = v
	}
	sep := "?"
	if strings.Contains(p.AuthURL, "?") {
		sep = "&"
	}
	return p.AuthURL + sep + q.Encode()
}

// Exchange trades an authorization code for an access token.
func (p *Provider) Exchange(ctx context.Context, c *http.Client, clientID, secret, redirectURI, code string) (string, error) {
	form := url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"redirect_uri":  {redirectURI},
		"client_id":     {clientID},
		"client_secret": {secret},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.TokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	var out struct {
		AccessToken string `json:"access_token"`
		Error       string `json:"error"`
		Description string `json:"error_description"`
	}
	if err := doJSON(c, req, &out, true); err != nil {
		return "", err
	}
	if out.AccessToken == "" {
		if out.Error != "" {
			return "", fmt.Errorf("%s: %s %s", p.Name, out.Error, out.Description)
		}
		return "", fmt.Errorf("%s returned no access token", p.Name)
	}
	return out.AccessToken, nil
}

// Identity reads the signed-in account.
func (p *Provider) Identity(ctx context.Context, c *http.Client, token string) (*Identity, error) {
	id, err := p.identity(ctx, c, p, token)
	if err != nil {
		return nil, err
	}
	if id.ID == "" {
		return nil, fmt.Errorf("%s returned no account id", p.Name)
	}
	id.Email = strings.TrimSpace(id.Email)
	return id, nil
}

func get(ctx context.Context, c *http.Client, u, token string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/json")
	return doJSON(c, req, out, false)
}

// doJSON sends a request and decodes the JSON answer. Token endpoints
// describe errors in a JSON body, so errorBody lets those through.
func doJSON(c *http.Client, req *http.Request, out any, errorBody bool) error {
	// GitHub's API rejects requests without a User-Agent.
	req.Header.Set("User-Agent", "Phoenix-Panel")
	res, err := c.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		return err
	}
	if res.StatusCode >= 400 && !(errorBody && res.StatusCode < 500) {
		return fmt.Errorf("%s answered %d", req.URL.Host, res.StatusCode)
	}
	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("%s answered %d with invalid JSON", req.URL.Host, res.StatusCode)
	}
	return nil
}

func discordIdentity(ctx context.Context, c *http.Client, p *Provider, token string) (*Identity, error) {
	var u struct {
		ID         string  `json:"id"`
		Username   string  `json:"username"`
		GlobalName *string `json:"global_name"`
		Email      *string `json:"email"`
		Verified   bool    `json:"verified"`
	}
	if err := get(ctx, c, p.UserURL, token, &u); err != nil {
		return nil, err
	}
	id := &Identity{ID: u.ID, Username: u.Username, Name: u.Username, EmailVerified: u.Verified}
	if u.GlobalName != nil && *u.GlobalName != "" {
		id.Name = *u.GlobalName
	}
	if u.Email != nil {
		id.Email = *u.Email
	}
	return id, nil
}

func googleIdentity(ctx context.Context, c *http.Client, p *Provider, token string) (*Identity, error) {
	var u struct {
		Sub           string `json:"sub"`
		Email         string `json:"email"`
		EmailVerified any    `json:"email_verified"`
		Name          string `json:"name"`
		GivenName     string `json:"given_name"`
	}
	if err := get(ctx, c, p.UserURL, token, &u); err != nil {
		return nil, err
	}
	verified := false
	switch v := u.EmailVerified.(type) {
	case bool:
		verified = v
	case string:
		verified, _ = strconv.ParseBool(v)
	}
	username := u.Email
	if i := strings.Index(username, "@"); i > 0 {
		username = username[:i]
	}
	return &Identity{ID: u.Sub, Email: u.Email, EmailVerified: verified, Name: u.Name, Username: username}, nil
}

func githubIdentity(ctx context.Context, c *http.Client, p *Provider, token string) (*Identity, error) {
	var u struct {
		ID    int64   `json:"id"`
		Login string  `json:"login"`
		Name  *string `json:"name"`
	}
	if err := get(ctx, c, p.UserURL, token, &u); err != nil {
		return nil, err
	}
	if u.ID == 0 {
		return nil, errors.New("GitHub returned no account id")
	}
	id := &Identity{ID: strconv.FormatInt(u.ID, 10), Username: u.Login, Name: u.Login}
	if u.Name != nil && *u.Name != "" {
		id.Name = *u.Name
	}
	// The profile's email is optional and not necessarily verified; the
	// primary verified address from /user/emails is used instead.
	var emails []struct {
		Email    string `json:"email"`
		Primary  bool   `json:"primary"`
		Verified bool   `json:"verified"`
	}
	if err := get(ctx, c, p.emailsURL, token, &emails); err == nil {
		for _, e := range emails {
			if e.Primary && e.Verified {
				id.Email, id.EmailVerified = e.Email, true
			}
		}
	}
	return id, nil
}
