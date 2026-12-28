package store

import (
	stdctx "context"
	"crypto/subtle"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	auth "github.com/go-oauth2/oauth2/v4"
	"github.com/go-oauth2/oauth2/v4/manage"
	"github.com/go-oauth2/oauth2/v4/models"
)

// A delegated connection is a revocable credential in the existing profile.
// Only hashes of its secrets are stored. No OAuth tables are archived.
const oauthSchema = `
CREATE TABLE IF NOT EXISTS oauth_clients(id TEXT PRIMARY KEY, metadata TEXT NOT NULL, secret TEXT NOT NULL, created TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS oauth_codes(hash TEXT PRIMARY KEY,client TEXT NOT NULL,resource TEXT NOT NULL,expires TEXT NOT NULL,details TEXT NOT NULL,info TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS oauth_grants(token TEXT PRIMARY KEY REFERENCES tokens(id),client TEXT NOT NULL,resource TEXT NOT NULL,access TEXT NOT NULL UNIQUE,access_until TEXT NOT NULL,refresh TEXT NOT NULL UNIQUE,info TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS oauth_spent(hash TEXT PRIMARY KEY,client TEXT NOT NULL,token TEXT NOT NULL);
`
const oauthLife = 30 * 24 * time.Hour

type OAuthClient struct {
	ID        string   `json:"client_id,omitempty"`
	Name      string   `json:"client_name"`
	Redirects []string `json:"redirect_uris"`
	Method    string   `json:"token_endpoint_auth_method"`
	Grants    []string `json:"grant_types"`
	Responses []string `json:"response_types"`
	Scope     string   `json:"scope,omitempty"`
	Issued    int64    `json:"client_id_issued_at,omitempty"`
	Secret    string   `json:"client_secret,omitempty"`
	Expires   *int     `json:"client_secret_expires_at,omitempty"`
	hash      string
}

func (c *OAuthClient) GetID() string     { return c.ID }
func (c *OAuthClient) GetUserID() string { return "" }
func (c *OAuthClient) GetSecret() string { return "" }
func (c *OAuthClient) GetDomain() string { return c.ID }
func (c *OAuthClient) IsPublic() bool    { return c.Method == "none" }
func (c *OAuthClient) VerifyPassword(v string) bool {
	if c.IsPublic() {
		return v == ""
	}
	return v != "" && subtle.ConstantTimeCompare([]byte(c.hash), []byte(Hash(v))) == 1
}
func (s *Store) RegisterOAuthClient(c *OAuthClient) error {
	c.ID, c.Issued, c.Secret, c.Expires = NewSecret("client_"), time.Now().Unix(), "", nil
	secret := ""
	if !c.IsPublic() {
		secret = NewSecret("secret_")
		c.Expires = new(int)
	}
	err := s.Write(func(t *Tx) error {
		if _, err := t.Exec(`DELETE FROM oauth_clients WHERE created<? AND id NOT IN (SELECT client FROM oauth_grants)`, stamp(time.Now().Add(-30*24*time.Hour))); err != nil {
			return err
		}
		var total int
		if err := t.QueryRow(`SELECT count(*) FROM oauth_clients`).Scan(&total); err != nil {
			return err
		}
		if total >= 10000 {
			return fail(429, "temporarily_unavailable", "Too many client registrations.")
		}
		_, err := t.Exec(`INSERT INTO oauth_clients VALUES(?,?,?,?)`, c.ID, js(c), Hash(secret), Now())
		return err
	})
	if err == nil {
		c.Secret = secret
	}
	return err
}
func oauthClient(q querier, id string) (*OAuthClient, error) {
	var c OAuthClient
	var raw string
	if err := q.QueryRow(`SELECT metadata,secret FROM oauth_clients WHERE id=?`, id).Scan(&raw, &c.hash); err != nil {
		return nil, noRows(err)
	}
	if err := json.Unmarshal([]byte(raw), &c); err != nil {
		return nil, err
	}
	return &c, nil
}
func (s *Store) OAuthClient(id string) (*OAuthClient, error) { return oauthClient(s.rd, id) }

type Delegation struct{ Agent, Role, Collection, Handle, Name string }
type OAuthRequest struct{ Client, Redirect, Challenge, Resource, Scope string }
type Exchange struct{ Client, Secret, Resource, Code, Verifier, Redirect, Refresh, Scope string }
type OAuthPair struct {
	Access  string `json:"access_token"`
	Refresh string `json:"refresh_token"`
	Scope   string `json:"scope"`
	Type    string `json:"token_type"`
	Seconds int    `json:"expires_in"`
}

func oidcOwner(q querier, p *Principal, issuer string) bool {
	if p == nil || p.Role != "owner" || p.Sess == "" || issuer == "" {
		return false
	}
	var sub string
	err := q.QueryRow(`SELECT u.sub FROM users u JOIN sessions s ON s.user_id=u.id WHERE u.owner=1 AND s.hash=? AND s.expires>?`, p.Sess, Now()).Scan(&sub)
	return err == nil && strings.HasPrefix(sub, issuer+"|")
}
func (s *Store) OIDCOwner(p *Principal, issuer string) bool { return oidcOwner(s.rd, p, issuer) }

func (d *Delegation) validate(q querier) error {
	if !slices.Contains([]string{"view", "comment", "edit"}, d.Role) || d.Agent == "" || d.Collection == "" {
		return errAuth
	}
	var n int
	if err := q.QueryRow(`SELECT count(*) FROM agents WHERE id=? AND disabled=0`, d.Agent).Scan(&n); err != nil || n != 1 {
		return errAuth
	}
	if d.Collection != "*" {
		if err := q.QueryRow(`SELECT count(*) FROM collections WHERE id=?`, d.Collection).Scan(&n); err != nil || n != 1 {
			return errAuth
		}
	}
	return nil
}

type oauthTx struct {
	*Tx
	client   *OAuthClient
	resource string
	grant    *Delegation
}
type authCodes struct{}

func (authCodes) Token(stdctx.Context, *auth.GenerateBasic) (string, error) {
	return NewSecret("exc_"), nil
}

type accessTokens struct{}

func (accessTokens) Token(stdctx.Context, *auth.GenerateBasic, bool) (string, string, error) {
	return NewSecret("exa_"), NewSecret("exr_"), nil
}

// The protocol library performs code/PKCE validation and expiry checks.
// Its consumptions, issuance and the application grant commit together.
func (v *oauthTx) manager() *manage.Manager {
	m := manage.NewManager()
	m.MapClientStorage(v)
	m.MapTokenStorage(v)
	m.MapAuthorizeGenerate(authCodes{})
	m.MapAccessGenerate(accessTokens{})
	m.SetAuthorizeCodeExp(5 * time.Minute)
	m.SetAuthorizeCodeTokenCfg(&manage.Config{AccessTokenExp: time.Hour, RefreshTokenExp: oauthLife, IsGenerateRefresh: true})
	m.SetRefreshTokenCfg(&manage.RefreshingConfig{IsGenerateRefresh: true, IsRemoveRefreshing: true, AccessTokenExp: time.Hour})
	m.SetValidateURIHandler(func(id, redirect string) error {
		if id != v.client.ID || !slices.Contains(v.client.Redirects, redirect) {
			return errAuth
		}
		return nil
	})
	return m
}
func (v *oauthTx) GetByID(_ stdctx.Context, id string) (auth.ClientInfo, error) {
	if v.client.ID != id {
		return nil, errAuth
	}
	return v.client, nil
}
func (v *oauthTx) Create(_ stdctx.Context, info auth.TokenInfo) error {
	record, ok := info.(*models.Token)
	if !ok || record.ClientID != v.client.ID {
		return errAuth
	}
	safe := *record
	safe.Code, safe.Access, safe.Refresh = "", "", ""
	if record.Code != "" {
		_, err := v.Exec(`INSERT INTO oauth_codes VALUES(?,?,?,?,?,?)`, Hash(record.Code), record.ClientID, v.resource, stamp(record.CodeCreateAt.Add(record.CodeExpiresIn)), js(v.grant), js(safe))
		return err
	}
	if record.Access == "" || record.Refresh == "" {
		return errAuth
	}
	if d := v.grant; d != nil {
		if err := d.validate(v); err != nil {
			return err
		}
		var col any
		if d.Collection != "*" {
			col = d.Collection
		}
		name := clip("OAuth · "+v.client.Name, 60)
		// A random, discarded value cannot double as an API token.
		if _, err := v.Exec(`INSERT INTO tokens(id,hash,name,role,collection_id,created,expires) VALUES(?,?,?,?,?,?,?)`, record.UserID, Hash(NewSecret("")), name, d.Role, col, Now(), stamp(record.RefreshCreateAt.Add(oauthLife))); err != nil {
			return err
		}
		if err := linkCredential(v.Tx.Tx, record.UserID, name, d.Agent); err != nil {
			return err
		}
		if _, err := v.Exec(`INSERT INTO oauth_grants VALUES(?,?,?,?,?,?,?)`, record.UserID, record.ClientID, v.resource, Hash(record.Access), stamp(record.AccessCreateAt.Add(record.AccessExpiresIn)), Hash(record.Refresh), js(safe)); err != nil {
			return err
		}
		return nil
	}
	rs, err := v.Exec(`UPDATE oauth_grants SET access=?,access_until=?,refresh=?,info=? WHERE token=? AND client=? AND resource=?`, Hash(record.Access), stamp(record.AccessCreateAt.Add(record.AccessExpiresIn)), Hash(record.Refresh), js(safe), record.UserID, record.ClientID, v.resource)
	if err != nil {
		return err
	}
	if n, _ := rs.RowsAffected(); n != 1 {
		return errAuth
	}
	return nil
}
func (v *oauthTx) GetByCode(_ stdctx.Context, code string) (auth.TokenInfo, error) {
	var raw, d string
	var ti models.Token
	if err := v.QueryRow(`SELECT info,details FROM oauth_codes WHERE hash=? AND client=? AND resource=? AND expires>?`, Hash(code), v.client.ID, v.resource, Now()).Scan(&raw, &d); err != nil {
		return nil, errAuth
	}
	if json.Unmarshal([]byte(raw), &ti) != nil || json.Unmarshal([]byte(d), &v.grant) != nil || v.grant == nil {
		return nil, errAuth
	}
	ti.Code = code
	return &ti, nil
}
func (v *oauthTx) RemoveByCode(_ stdctx.Context, code string) error {
	_, err := v.Exec(`DELETE FROM oauth_codes WHERE hash=? AND client=? AND resource=?`, Hash(code), v.client.ID, v.resource)
	return err
}
func (v *oauthTx) ConsumeByCode(ctx stdctx.Context, code string) (auth.TokenInfo, error) {
	ti, err := v.GetByCode(ctx, code)
	if err != nil {
		return nil, err
	}
	return ti, v.RemoveByCode(ctx, code)
}

const validGrant = ` FROM oauth_grants g JOIN tokens t ON t.id=g.token JOIN agent_keys k ON k.token=t.id JOIN agents a ON a.id=k.agent
 WHERE a.disabled=0 AND t.revoked IS NULL AND t.expires>? AND g.resource=? `

func (v *oauthTx) loadPair(filter, token string) (*models.Token, error) {
	var raw string
	if err := v.QueryRow(`SELECT g.info`+validGrant+`AND g.client=? AND `+filter+`=?`, Now(), v.resource, v.client.ID, Hash(token)).Scan(&raw); err != nil {
		return nil, errAuth
	}
	var ti models.Token
	if err := json.Unmarshal([]byte(raw), &ti); err != nil {
		return nil, err
	}
	return &ti, nil
}
func (v *oauthTx) GetByAccess(_ stdctx.Context, access string) (auth.TokenInfo, error) {
	ti, err := v.loadPair("g.access", access)
	if err != nil {
		return nil, err
	}
	ti.Access = access
	return ti, nil
}
func (v *oauthTx) GetByRefresh(_ stdctx.Context, refresh string) (auth.TokenInfo, error) {
	ti, err := v.loadPair("g.refresh", refresh)
	if err != nil {
		return nil, err
	}
	ti.Refresh = refresh
	return ti, nil
}
func (v *oauthTx) ConsumeByRefresh(ctx stdctx.Context, refresh string) (auth.TokenInfo, error) {
	ti, err := v.GetByRefresh(ctx, refresh)
	if err != nil {
		return nil, err
	}
	// The row is replaced by Create in this same writer transaction.
	_, err = v.Exec(`INSERT INTO oauth_spent VALUES(?,?,?)`, Hash(refresh), v.client.ID, ti.GetUserID())
	return ti, err
}
func (v *oauthTx) RemoveByAccess(_ stdctx.Context, token string) error  { return v.revoke(token) }
func (v *oauthTx) RemoveByRefresh(_ stdctx.Context, token string) error { return v.revoke(token) }
func (v *oauthTx) revoke(token string) error {
	var id string
	h := Hash(token)
	err := v.QueryRow(`SELECT token FROM oauth_grants WHERE client=? AND resource=? AND (access=? OR refresh=?)`, v.client.ID, v.resource, h, h).Scan(&id)
	if err == sql.ErrNoRows {
		return nil
	}
	if err != nil {
		return err
	}
	return v.end(id)
}
func (v *oauthTx) end(id string) error {
	_, err := v.Exec(`UPDATE tokens SET revoked=? WHERE id=? AND revoked IS NULL`, Now(), id)
	if err == nil {
		v.emit("", "access", "token:"+id)
	}
	return err
}

var _ auth.AtomicTokenStore = (*oauthTx)(nil)

func (s *Store) Authorize(ctx stdctx.Context, p *Principal, issuer string, r OAuthRequest, d Delegation) (string, error) {
	var code string
	err := s.Write(func(t *Tx) error {
		if !oidcOwner(t, p, issuer) {
			return errAuth
		}
		c, err := oauthClient(t, r.Client)
		if err != nil {
			return err
		}
		if d.Agent == "new" {
			d.Name = strings.TrimSpace(d.Name)
			d.Handle = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(d.Handle), "@"))
			if d.Name == "" || len(d.Name) > 100 || !handleOK.MatchString(d.Handle) || d.Handle == "owner" {
				return errAuth
			}
			d.Agent = NewID()
			if _, err = t.Exec(`INSERT INTO agents(id,name,handle) VALUES(?,?,?)`, d.Agent, d.Name, d.Handle); err != nil {
				return err
			}
		}
		if err := d.validate(t); err != nil {
			return err
		}
		if _, err = t.Exec(`DELETE FROM oauth_codes WHERE expires<=?`, Now()); err != nil {
			return err
		}
		v := &oauthTx{t, c, r.Resource, &d}
		ti, err := v.manager().GenerateAuthToken(ctx, auth.Code, &auth.TokenGenerateRequest{
			ClientID: c.ID, UserID: NewID(), RedirectURI: r.Redirect, Scope: r.Scope, CodeChallenge: r.Challenge, CodeChallengeMethod: auth.CodeChallengeS256,
		})
		if err != nil {
			return err
		}
		code = ti.GetCode()
		return nil
	})
	return code, err
}
func (s *Store) Exchange(ctx stdctx.Context, e Exchange) (*OAuthPair, error) {
	var pair *OAuthPair
	err := s.Write(func(t *Tx) error {
		c, err := oauthClient(t, e.Client)
		if err != nil || !c.VerifyPassword(e.Secret) {
			return errAuth
		}
		v := &oauthTx{t, c, e.Resource, nil}
		in := &auth.TokenGenerateRequest{ClientID: c.ID, ClientSecret: e.Secret, Code: e.Code, CodeVerifier: e.Verifier, RedirectURI: e.Redirect, Refresh: e.Refresh}
		var ti auth.TokenInfo
		if e.Refresh != "" {
			// A spent token presented to the right client indicates a stolen family.
			var token string
			err = t.QueryRow(`SELECT h.token FROM oauth_spent h JOIN oauth_grants g ON h.token=g.token WHERE h.hash=? AND h.client=? AND g.resource=?`, Hash(e.Refresh), c.ID, e.Resource).Scan(&token)
			if err == nil {
				return v.end(token)
			}
			if !errors.Is(err, sql.ErrNoRows) {
				return err
			}
			prior, err := v.GetByRefresh(ctx, e.Refresh)
			if err != nil || prior.GetClientID() != c.ID || (e.Scope != "" && e.Scope != prior.GetScope()) {
				return errAuth
			}
			ti, err = v.manager().RefreshAccessToken(ctx, in)
			if err != nil {
				return err
			}
		} else {
			ti, err = v.manager().GenerateAccessToken(ctx, auth.AuthorizationCode, in)
			if err != nil {
				return err
			}
		}
		pair = &OAuthPair{ti.GetAccess(), ti.GetRefresh(), ti.GetScope(), "Bearer", int(ti.GetAccessExpiresIn() / time.Second)}
		return nil
	})
	if err != nil || pair == nil {
		return nil, errAuth
	}
	return pair, nil
}

func (s *Store) RevokeOAuth(c *OAuthClient, resource, secret string) error {
	return s.Write(func(t *Tx) error { return (&oauthTx{t, c, resource, nil}).revoke(secret) })
}
func (s *Store) MCPAccess(secret, resource string) (*Principal, error) {
	p := Principal{Kind: "agent", OAuth: Hash(secret)}
	var used sql.NullString
	err := s.rd.QueryRow(`SELECT t.id,t.name,t.role,coalesce(t.collection_id,''),a.id,a.handle,a.name,t.used`+validGrant+`AND g.access=? AND g.access_until>?`, Now(), resource, p.OAuth, Now()).Scan(&p.ID, &p.Via, &p.Role, &p.Collection, &p.Agent, &p.Handle, &p.ProfileName, &used)
	if err != nil {
		return nil, errAuth
	}
	if !used.Valid || used.String < stamp(time.Now().Add(-time.Minute)) {
		if err := s.Write(func(t *Tx) error { _, e := t.Exec(`UPDATE tokens SET used=? WHERE id=?`, Now(), p.ID); return e }); err != nil {
			return nil, err
		}
	}
	p.ID = "token:" + p.ID
	p.Name = p.ProfileName
	return &p, nil
}
