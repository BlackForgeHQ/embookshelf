// SPDX-License-Identifier: AGPL-3.0-or-later

package handler

import (
	"errors"
	"log/slog"
	"net/http"
	"net/url"

	"github.com/gin-gonic/gin"

	"github.com/blackforge/embookshelf/internal/auth"
	"github.com/blackforge/embookshelf/internal/repo"
	"github.com/blackforge/embookshelf/internal/service"
)

// OIDCConfig returns the public list of enabled providers + the
// forward-auth notice flag — the login page uses this to render one
// "Sign in with …" button per provider and to swap the local form
// for an SSO-only notice when the deployment is gated by an upstream
// proxy. Safe to serve unauthenticated: no secrets.
func (h *Handler) OIDCConfig(c *gin.Context) {
	resp := gin.H{
		"providers":            []any{},
		"forceOnly":            false,
		"forwardAuthEnabled":   false,
		"hideLocalLogin":       false,
		"forwardAuthLogoutUrl": "",
	}
	if h.oidc != nil {
		cfg, err := h.oidc.PublicConfig(c.Request.Context())
		if err != nil {
			writeServerError(c, "oidc public config", err)
			return
		}
		resp["providers"] = cfg.Providers
		resp["forceOnly"] = cfg.ForceOnly
	}
	if h.fwdAuthHolder != nil {
		if fa := h.fwdAuthHolder.Get(); fa != nil && fa.Enabled {
			resp["forwardAuthEnabled"] = true
			resp["hideLocalLogin"] = fa.HideLocalForm
			resp["forwardAuthLogoutUrl"] = fa.LogoutURL
		}
	}
	c.JSON(http.StatusOK, resp)
}

// OIDCLogin initiates the flow for the provider slug in the URL.
func (h *Handler) OIDCLogin(c *gin.Context) {
	if h.oidc == nil {
		writeError(c, http.StatusNotFound, "OIDC is not configured")
		return
	}
	slug := c.Param("slug")
	authURL, err := h.oidc.AuthURL(c.Request.Context(), slug, requestOrigin(c))
	if err != nil {
		switch {
		case errors.Is(err, service.ErrOIDCUnknownProvider):
			writeError(c, http.StatusNotFound, "unknown provider")
		case errors.Is(err, service.ErrOIDCDisabled), errors.Is(err, service.ErrOIDCNotConfigured):
			writeError(c, http.StatusNotFound, "provider is not enabled")
		default:
			writeServerError(c, "oidc auth url", err)
		}
		return
	}
	c.Redirect(http.StatusFound, authURL)
}

// OIDCCallback trades the authorization code for a session (login
// flow) or attaches an identity to the signed-in user (link flow).
// The state token carries the intent + provider slug; the service
// dispatches based on those and returns a discriminated outcome.
//
// A refusal lands where the browser can read it: the account page when
// somebody is signed in, the login page otherwise. The login page sends
// a signed-in visitor home without showing its error.
func (h *Handler) OIDCCallback(c *gin.Context) {
	if h.oidc == nil {
		writeError(c, http.StatusNotFound, "OIDC is not configured")
		return
	}

	// The session user, if any, so link-intent flows can verify the
	// callback fired in the same browser that initiated the link.
	// Login-intent flows ignore this and always issue a session.
	var sessionUserID string
	if u := auth.UserFromContext(c.Request.Context()); u != nil {
		sessionUserID = u.ID
	}
	refuse := func(code string) {
		if sessionUserID != "" {
			c.Redirect(http.StatusFound, "/account?error="+url.QueryEscape(code))
			return
		}
		c.Redirect(http.StatusFound, "/login?oidcError="+url.QueryEscape(code))
	}

	if errParam := c.Query("error"); errParam != "" {
		refuse(errParam)
		return
	}
	code := c.Query("code")
	state := c.Query("state")
	if code == "" || state == "" {
		refuse("invalidRequest")
		return
	}

	out, err := h.oidc.Exchange(c.Request.Context(), code, state, c.Request.UserAgent(), sessionUserID)
	if err != nil {
		if errors.Is(err, service.ErrOIDCPendingApproval) {
			c.Redirect(http.StatusFound, "/login/pending")
			return
		}
		// Always the account page, signed in or not: it asks a signed-out
		// browser to sign in, then says why the link did not finish.
		if errors.Is(err, service.ErrOIDCLinkUserMismatch) {
			c.Redirect(http.StatusFound, "/account?error=session_expired")
			return
		}
		refuse(oidcCallbackRefusal(err))
		return
	}
	if out.Intent == service.IntentLink {
		c.Redirect(http.StatusFound, "/account?linked="+out.Provider)
		return
	}
	auth.SetSessionCookie(c, out.Session.ID, service.SessionTTL, h.Secure())
	c.Redirect(http.StatusFound, "/")
}

// oidcCallbackRefusal is the code the login page renders for a failed
// callback. Every refusal reaches the browser as a code and nothing else,
// so one that no code explains — an unhandled provisioning status, a
// store that failed mid-flow — would otherwise leave no trace at all:
// this logs those, and only those, before answering the same way.
func oidcCallbackRefusal(err error) string {
	code := oidcErrorCode(err)
	if code == "unknown" {
		slog.Error("oidc callback", "err", err)
	}
	return code
}

func oidcErrorCode(err error) string {
	switch {
	case errors.Is(err, service.ErrOIDCStateMismatch):
		return "stateMismatch"
	case errors.Is(err, service.ErrOIDCLoginNotAllowed):
		return "userNotProvisioned"
	case errors.Is(err, service.ErrOIDCDisabled):
		return "disabled"
	case errors.Is(err, service.ErrOIDCNotConfigured):
		return "notConfigured"
	case errors.Is(err, service.ErrOIDCUnknownProvider):
		return "notConfigured"
	case errors.Is(err, service.ErrOIDCPendingApproval):
		return "pendingApproval"
	case errors.Is(err, service.ErrOIDCEmailClaimMissing):
		// Not a user error: the IdP completed the exchange but its claim
		// mapping (or its scopes) never yielded an email. Its own code so
		// the login page can name the missing claim and point at the
		// provider settings instead of telling the operator to try again.
		return "emailClaimMissing"
	// The two ways a link is refused. The account page has the words.
	case errors.Is(err, repo.ErrIdentityForeignUser):
		return "already_linked_elsewhere"
	case errors.Is(err, repo.ErrIdentityProviderLinked):
		return "provider_already_linked"
	default:
		return "unknown"
	}
}
