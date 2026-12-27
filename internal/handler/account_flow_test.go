// SPDX-License-Identifier: AGPL-3.0-or-later

package handler

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/coreos/go-oidc/v3/oidc/oidctest"
	"github.com/gin-gonic/gin"

	"github.com/blackforge/embookshelf/internal/auth"
	"github.com/blackforge/embookshelf/internal/config"
	"github.com/blackforge/embookshelf/internal/model"
	"github.com/blackforge/embookshelf/internal/repo"
	"github.com/blackforge/embookshelf/internal/repo/repotest"
	"github.com/blackforge/embookshelf/internal/service"
)

// accountFixture is the real engine over a real database: these flows
// broke in the wiring between a route, its middleware and the session
// store, which is what a handler called directly does not have.
type accountFixture struct {
	engine     *gin.Engine
	auth       *service.AuthService
	users      *repo.UserRepo
	identities *repo.IdentityRepo
	settings   *repo.AppSettingsRepo
}

func newAccountFixture(t *testing.T) accountFixture {
	t.Helper()
	gin.SetMode(gin.TestMode)

	d := repotest.New(t)
	f := accountFixture{
		users:      repo.NewUserRepo(d),
		identities: repo.NewIdentityRepo(d),
		settings:   repo.NewAppSettingsRepo(d, nil),
	}
	sessions := repo.NewSessionRepo(d)
	f.auth = service.NewAuthService(f.users, sessions, nil)
	h := &Handler{
		cfg:        config.Config{AllowedOrigins: []string{"http://localhost:5173"}},
		auth:       f.auth,
		identities: f.identities,
		oidc:       service.NewOIDCService(f.settings, f.users, sessions, f.identities, "http://books.test"),
	}
	f.engine = h.Engine()
	return f
}

func (f accountFixture) user(t *testing.T, email, password string) model.User {
	t.Helper()
	hash := ""
	if password != "" {
		var err error
		if hash, err = auth.HashPassword(password); err != nil {
			t.Fatalf("hash: %v", err)
		}
	}
	u, err := f.users.Create(context.Background(), email, "", hash, model.RoleUser)
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	return u
}

func (f accountFixture) signIn(t *testing.T, userID string) *http.Cookie {
	t.Helper()
	s, err := f.auth.IssueSession(context.Background(), userID, "test")
	if err != nil {
		t.Fatalf("issue session: %v", err)
	}
	return &http.Cookie{Name: auth.SessionCookieName, Value: s.ID}
}

func (f accountFixture) do(method, target, body string, cookie *http.Cookie) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, target, strings.NewReader(body))
	r.Header.Set("Origin", "http://"+r.Host)
	r.Header.Set("Content-Type", "application/json")
	if cookie != nil {
		r.AddCookie(cookie)
	}
	rec := httptest.NewRecorder()
	f.engine.ServeHTTP(rec, r)
	return rec
}

func TestPasswordRoutesEvictOnlyWhenACredentialIsReplaced(t *testing.T) {
	const old, next = "correct horse battery", "staple another horse"

	for _, tc := range []struct {
		name, had, route, body string
		wantAfter              int
	}{
		{
			"changing a password signs every device out",
			old, "/api/v1/me/password",
			fmt.Sprintf(`{"current":%q,"next":%q}`, old, next),
			http.StatusUnauthorized,
		},
		{
			// There is no old credential for a session to outlive, and
			// evicting would sign the user out in the middle of the flow.
			"setting a first password keeps them signed in",
			"", "/api/v1/account/password/set",
			fmt.Sprintf(`{"next":%q}`, next),
			http.StatusOK,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newAccountFixture(t)
			u := f.user(t, "reader@example.com", tc.had)
			here, elsewhere := f.signIn(t, u.ID), f.signIn(t, u.ID)

			if rec := f.do(http.MethodPost, tc.route, tc.body, here); rec.Code != http.StatusNoContent {
				t.Fatalf("POST %s = %d, want 204: %s", tc.route, rec.Code, rec.Body)
			}

			for name, cookie := range map[string]*http.Cookie{"this device": here, "another device": elsewhere} {
				if rec := f.do(http.MethodGet, "/api/v1/me", "", cookie); rec.Code != tc.wantAfter {
					t.Errorf("GET /me on %s = %d, want %d", name, rec.Code, tc.wantAfter)
				}
			}
			if _, err := f.auth.Verify(context.Background(), u.Email, next); err != nil {
				t.Errorf("the new password does not sign in: %v", err)
			}
		})
	}
}

// fakeIdP is an OpenID provider that signs in whoever subject names.
type fakeIdP struct {
	url     string
	subject string
	nonce   string
	email   string // the email claims, as JSON members
}

func newFakeIdP(t *testing.T) *fakeIdP {
	t.Helper()
	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	disc := &oidctest.Server{PublicKeys: []oidctest.PublicKey{
		{PublicKey: priv.Public(), KeyID: "k1", Algorithm: oidc.RS256},
	}}
	idp := &fakeIdP{subject: "sub-1", email: `"email":"reader@idp.test"`}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/token" {
			disc.ServeHTTP(w, r)
			return
		}
		claims := fmt.Sprintf(`{"iss":%q,"aud":"client","sub":%q,"nonce":%q,"exp":%d,%s}`,
			idp.url, idp.subject, idp.nonce, time.Now().Add(time.Hour).Unix(), idp.email)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token": "at", "token_type": "Bearer",
			"id_token": oidctest.SignIDToken(priv, "k1", oidc.RS256, claims),
		})
	}))
	t.Cleanup(srv.Close)
	idp.url = srv.URL
	disc.SetIssuer(srv.URL)
	return idp
}

// The whole round trip a Connect button makes: start the link, approve at
// the provider, come back. Every way it can end has to land on the
// account page, because the login page sends a signed-in browser home
// without showing what went wrong.
func TestConnectingAProviderFromTheAccountPage(t *testing.T) {
	ctx := context.Background()

	for _, tc := range []struct {
		name       string
		arrange    func(t *testing.T, f accountFixture, idp *fakeIdP, me model.User)
		callback   func(state string) string
		signedOut  bool
		want       string
		wantLinked bool
	}{
		{
			name:       "approved",
			want:       "/account?linked=generic",
			wantLinked: true,
		},
		{
			name: "someone else's identity",
			arrange: func(t *testing.T, f accountFixture, idp *fakeIdP, _ model.User) {
				other := f.user(t, "other@example.com", "")
				if _, err := f.identities.Insert(ctx, other.ID, "generic", idp.url, idp.subject, ""); err != nil {
					t.Fatalf("seed identity: %v", err)
				}
			},
			want: "/account?error=already_linked_elsewhere",
		},
		{
			name: "a second identity for the same provider",
			arrange: func(t *testing.T, f accountFixture, idp *fakeIdP, me model.User) {
				if _, err := f.identities.Insert(ctx, me.ID, "generic", idp.url, "sub-0", ""); err != nil {
					t.Fatalf("seed identity: %v", err)
				}
			},
			want: "/account?error=provider_already_linked",
		},
		{
			name:     "cancelled at the provider",
			callback: func(state string) string { return "?error=access_denied&state=" + state },
			want:     "/account?error=access_denied",
		},
		{
			name:      "signed out in the meantime",
			signedOut: true,
			want:      "/account?error=session_expired",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, idp := newAccountFixture(t), newFakeIdP(t)
			if err := f.settings.SetGenericOIDC(ctx, repo.GenericOIDCConfig{
				Enabled: true, ClientID: "client", IssuerURI: idp.url,
			}); err != nil {
				t.Fatalf("configure provider: %v", err)
			}
			me := f.user(t, "reader@example.com", "")
			cookie := f.signIn(t, me.ID)
			if tc.arrange != nil {
				tc.arrange(t, f, idp, me)
			}

			start := f.do(http.MethodGet, "/api/v1/account/oidc/link/generic", "", cookie)
			toIdP, err := url.Parse(start.Header().Get("Location"))
			if err != nil || start.Code != http.StatusFound {
				t.Fatalf("start = %d to %q (%v)", start.Code, start.Header().Get("Location"), err)
			}
			state := toIdP.Query().Get("state")
			idp.nonce = toIdP.Query().Get("nonce")

			query := "?code=c&state=" + state
			if tc.callback != nil {
				query = tc.callback(state)
			}
			if tc.signedOut {
				cookie = nil
			}
			back := f.do(http.MethodGet, "/api/v1/auth/oidc/callback"+query, "", cookie)

			if got := back.Header().Get("Location"); got != tc.want {
				t.Errorf("landed on %q, want %q", got, tc.want)
			}
			got, err := f.identities.GetByIssuerSubject(ctx, idp.url, idp.subject)
			if linked := err == nil && got.UserID == me.ID; linked != tc.wantLinked {
				t.Errorf("linked to me = %v, want %v", linked, tc.wantLinked)
			}
		})
	}
}

// A signed-out browser still gets its refusal on the login page.
func TestRefusedLoginLandsOnTheLoginPage(t *testing.T) {
	f := newAccountFixture(t)

	rec := f.do(http.MethodGet, "/api/v1/auth/oidc/callback?code=c&state=unknown", "", nil)

	if got, want := rec.Header().Get("Location"), "/login?oidcError=stateMismatch"; got != want {
		t.Errorf("landed on %q, want %q", got, want)
	}
}

// Signing in with a provider finds an existing account by its email only when
// the provider says the address is theirs.
func TestSigningInFindsAnAccountOnlyByAVerifiedEmail(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name, claims, emailClaim string
		want                     string
	}{
		{name: "verified", claims: `"email":"Reader@example.com","email_verified":true`, want: "/"},
		{name: "verified, as a string", claims: `"email":"reader@example.com","email_verified":"true"`, want: "/"},
		{name: "not verified", claims: `"email":"reader@example.com","email_verified":false`, want: "/login?oidcError=userNotProvisioned"},
		{name: "not said", claims: `"email":"reader@example.com"`, want: "/login?oidcError=userNotProvisioned"},
		{
			name: "said of another address", emailClaim: "upn",
			claims: `"email":"me@idp.test","email_verified":true,"upn":"reader@example.com"`,
			want:   "/login?oidcError=userNotProvisioned",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, idp := newAccountFixture(t), newFakeIdP(t)
			idp.email = tc.claims
			if err := f.settings.SetGenericOIDC(ctx, repo.GenericOIDCConfig{
				Enabled: true, ClientID: "client", IssuerURI: idp.url,
				ClaimMapping: repo.ClaimMapping{Email: tc.emailClaim},
			}); err != nil {
				t.Fatalf("configure provider: %v", err)
			}
			me := f.user(t, "reader@example.com", "")

			toIdP, err := url.Parse(f.do(http.MethodGet, "/api/v1/auth/oidc/generic", "", nil).Header().Get("Location"))
			if err != nil {
				t.Fatal(err)
			}
			idp.nonce = toIdP.Query().Get("nonce")
			back := f.do(http.MethodGet, "/api/v1/auth/oidc/callback?code=c&state="+toIdP.Query().Get("state"), "", nil)

			if got := back.Header().Get("Location"); got != tc.want {
				t.Errorf("landed on %q, want %q", got, tc.want)
			}
			got, err := f.identities.GetByIssuerSubject(ctx, idp.url, idp.subject)
			if linked := err == nil && got.UserID == me.ID; linked != (tc.want == "/") {
				t.Errorf("linked = %v", linked)
			}
		})
	}
}

// Denying somebody ends what they have open and closes every way back in, and
// approving them again does not bring an old session back to life.
func TestADeniedUserIsOut(t *testing.T) {
	const password = "correct horse battery"
	ctx := context.Background()
	f := newAccountFixture(t)
	admin := f.user(t, "admin@example.com", "")
	me := f.user(t, "reader@example.com", password)
	cookie := f.signIn(t, me.ID)
	login := func() int {
		return f.do(http.MethodPost, "/api/v1/auth/login",
			`{"email":"reader@example.com","password":"`+password+`"}`, nil).Code
	}
	account := func(c *http.Cookie) int { return f.do(http.MethodGet, "/api/v1/account/identities", "", c).Code }
	if got := account(cookie); got != http.StatusOK {
		t.Fatalf("before: account = %d, want 200", got)
	}

	if _, err := f.auth.DenyUser(ctx, admin.ID, me.ID); err != nil {
		t.Fatalf("DenyUser: %v", err)
	}
	if got := account(cookie); got != http.StatusUnauthorized {
		t.Errorf("open session: account = %d, want 401", got)
	}
	if got := account(f.signIn(t, me.ID)); got != http.StatusUnauthorized {
		t.Errorf("a session issued anyway: account = %d, want 401", got)
	}
	if got := login(); got != http.StatusForbidden {
		t.Errorf("login = %d, want 403", got)
	}
	if _, err := f.auth.Verify(ctx, me.Email, password); !errors.Is(err, service.ErrAccountNotActive) {
		t.Errorf("e-reader sign-in: err = %v, want ErrAccountNotActive", err)
	}
	if _, err := f.auth.Verify(ctx, me.Email, "wrong password"); !errors.Is(err, service.ErrInvalidCredentials) {
		t.Errorf("wrong password: err = %v, want ErrInvalidCredentials", err)
	}

	if _, err := f.auth.ApproveUser(ctx, admin.ID, me.ID); err != nil {
		t.Fatalf("ApproveUser: %v", err)
	}
	if got := account(cookie); got != http.StatusUnauthorized {
		t.Errorf("old session after approval: account = %d, want 401", got)
	}
	if got := login(); got != http.StatusOK {
		t.Errorf("login after approval = %d, want 200", got)
	}
}
