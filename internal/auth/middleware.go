// SPDX-License-Identifier: AGPL-3.0-or-later

package auth

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/blackforge/embookshelf/internal/model"
	"github.com/blackforge/embookshelf/internal/repo"
)

// unauthorizedBody mirrors the shape the handler package writes for errors.
// Kept inline (not imported) so this package stays free of handler deps.
type unauthorizedBody struct {
	Error string `json:"error"`
}

// SessionCookieName is the cookie that carries the session ID.
const SessionCookieName = "embookshelf_session"

// SessionResolver is the minimal interface the middleware needs. *service.AuthService satisfies it.
type SessionResolver interface {
	UserBySession(ctx context.Context, sessionID string) (model.User, error)
}

// RequireAuth ensures a valid session exists and attaches the current user
// to the request context. On failure the JSON API gets a plain 401 — the
// React SPA decides how to react (typically `navigate('/login?next=...')`).
//
// Short-circuits when an upstream middleware (forward-auth) has already
// pinned a user to the request — the cookie path is one of two
// alternatives, not the only authentication channel. ADR-0022.
func RequireAuth(resolver SessionResolver) gin.HandlerFunc {
	return func(c *gin.Context) {
		if u := UserFromContext(c.Request.Context()); u != nil {
			c.Next()
			return
		}
		cookie, err := c.Cookie(SessionCookieName)
		if err != nil || cookie == "" {
			unauthorized(c)
			return
		}
		u, err := resolver.UserBySession(c.Request.Context(), cookie)
		if err != nil {
			if errors.Is(err, repo.ErrNotFound) {
				ClearSessionCookie(c)
			}
			unauthorized(c)
			return
		}
		c.Request = c.Request.WithContext(WithUser(c.Request.Context(), &u))
		c.Next()
	}
}

// OptionalAuth attaches the session's user when there is one and lets the
// request through either way. For a public route that answers differently
// to a signed-in browser — the OIDC callback, which finishes both a login
// and a link started from the account page.
func OptionalAuth(resolver SessionResolver) gin.HandlerFunc {
	return func(c *gin.Context) {
		if UserFromContext(c.Request.Context()) == nil {
			if cookie, err := c.Cookie(SessionCookieName); err == nil && cookie != "" {
				if u, err := resolver.UserBySession(c.Request.Context(), cookie); err == nil {
					c.Request = c.Request.WithContext(WithUser(c.Request.Context(), &u))
				}
			}
		}
		c.Next()
	}
}

// RequireRole gates a subroute on a role. Callers should always chain after
// RequireAuth — an unauthenticated request hits 403 here otherwise.
func RequireRole(roles ...model.Role) gin.HandlerFunc {
	return func(c *gin.Context) {
		u := UserFromContext(c.Request.Context())
		if u == nil {
			c.AbortWithStatus(http.StatusForbidden)
			return
		}
		for _, r := range roles {
			if u.Role == r {
				c.Next()
				return
			}
		}
		c.AbortWithStatus(http.StatusForbidden)
	}
}

// CSRFGuard rejects state-changing requests whose Origin/Referer does not
// match the request Host or an entry in `trustedOrigins`. This is the
// Lax-SameSite-cookie + origin-check pattern. `trustedOrigins` mirrors the
// CORS allowlist so a split dev setup (Vite on :5173 proxying to the Go
// backend on :6060, with `changeOrigin: true`) passes without loosening
// the rule in production.
//
// exemptPaths names routes that authenticate with a bearer token and
// never read the session cookie (ADR-0039 §3). CSRF rides an ambient
// credential; a route with none has nothing for it to ride, and its
// non-browser clients send no Origin at all. Exact paths only — an
// exemption that matched a prefix could quietly grow to cover a cookie
// route.
func CSRFGuard(trustedOrigins []string, exemptPaths ...string) gin.HandlerFunc {
	match := newOriginMatcher(trustedOrigins)
	exempt := make(map[string]struct{}, len(exemptPaths))
	for _, p := range exemptPaths {
		exempt[p] = struct{}{}
	}

	return func(c *gin.Context) {
		switch c.Request.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions:
			c.Next()
			return
		}
		if _, ok := exempt[c.Request.URL.Path]; ok {
			c.Next()
			return
		}
		// Forward-auth requests come from a trusted upstream proxy
		// (the trusted-IP gate already established provenance). The
		// proxy enforces same-origin for its own session cookie;
		// adding an Origin/Referer check here blocks legitimate
		// proxy-to-app calls without strengthening trust. ADR-0022.
		if ForwardAuthAttached(c) {
			c.Next()
			return
		}
		origin := c.Request.Header.Get("Origin")
		if origin == "" {
			origin = c.Request.Header.Get("Referer")
		}
		if origin == "" {
			// Missing Origin and Referer → likely CSRF (legit browsers send one).
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": "missing origin"})
			return
		}
		if msg := match(origin, c.Request.Host); msg != "" {
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": msg})
			return
		}
		c.Next()
	}
}

// PresentOriginGuard refuses a request whose Origin header is present and
// foreign, and lets one without an Origin through.
//
// For the bearer-token surface (ADR-0039 §3): its clients are not
// browsers and send no Origin, so requiring one would lock them out —
// but a request that *does* carry one came from a web page, and the MCP
// spec asks servers to refuse pages from elsewhere (DNS rebinding).
// Same allowlist and same-host rule as CSRFGuard.
func PresentOriginGuard(trustedOrigins []string) gin.HandlerFunc {
	match := newOriginMatcher(trustedOrigins)
	return func(c *gin.Context) {
		origin := c.Request.Header.Get("Origin")
		if origin == "" {
			c.Next()
			return
		}
		if msg := match(origin, c.Request.Host); msg != "" {
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": msg})
			return
		}
		c.Next()
	}
}

// newOriginMatcher compiles the allowlist once and returns the check
// both guards apply: "" when origin is the request's own host or a
// trusted origin, otherwise the refusal's message.
func newOriginMatcher(trustedOrigins []string) func(origin, host string) string {
	allowAny := false
	trusted := make(map[string]struct{}, len(trustedOrigins))
	for _, o := range trustedOrigins {
		o = strings.TrimSpace(o)
		if o == "" {
			continue
		}
		if o == "*" {
			allowAny = true
			continue
		}
		trusted[strings.ToLower(o)] = struct{}{}
	}
	return func(origin, host string) string {
		u, err := url.Parse(origin)
		if err != nil || u.Host == "" {
			return "bad origin"
		}
		if strings.EqualFold(u.Host, host) || allowAny {
			return ""
		}
		if _, ok := trusted[strings.ToLower(u.Scheme+"://"+u.Host)]; ok {
			return ""
		}
		return "origin mismatch"
	}
}

// sessionCookieAge is as good as forever. The session's own row says when it
// ends, and moves that with every use; a cookie that kept a clock of its own
// signed people out a week after they signed in, however much they used it.
const sessionCookieAge = 365 * 24 * time.Hour

// SetSessionCookie writes the session cookie with httponly + samesite=Lax.
// The `secure` flag should be true whenever the app is served over HTTPS; in
// local dev over plain HTTP we leave it off so the cookie is actually set.
func SetSessionCookie(c *gin.Context, sessionID string, secure bool) {
	c.SetSameSite(http.SameSiteLaxMode)
	c.SetCookie(SessionCookieName, sessionID, int(sessionCookieAge.Seconds()), "/", "", secure, true)
}

// ClearSessionCookie removes the session cookie.
func ClearSessionCookie(c *gin.Context) {
	c.SetSameSite(http.SameSiteLaxMode)
	c.SetCookie(SessionCookieName, "", -1, "/", "", false, true)
}

func unauthorized(c *gin.Context) {
	c.AbortWithStatusJSON(http.StatusUnauthorized, unauthorizedBody{Error: "authentication required"})
}
