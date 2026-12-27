// SPDX-License-Identifier: AGPL-3.0-or-later

package service

import (
	"context"
	"errors"
	"testing"

	"github.com/blackforge/embookshelf/internal/repo"
)

// fakeOIDCRows stands in for AppSettingsRepo: it prepares rows the way
// the real one does and records what a single Apply committed, so every
// rule below is reachable with no HTTP layer and no database (#195).
type fakeOIDCRows struct {
	committed []repo.SettingRow
	writes    int
	writeErr  error
}

func (f *fakeOIDCRows) PrepareOIDCRows(sub OIDCSubmission) ([]repo.SettingRow, error) {
	rows := make([]repo.SettingRow, 0, 5)
	for _, name := range []string{"GOOGLE", "GITHUB", "GENERIC", "AUTO", "FORCE"} {
		rows = append(rows, repo.SettingRow{Name: name})
	}
	return rows, nil
}

func (f *fakeOIDCRows) SetRows(_ context.Context, rows []repo.SettingRow) error {
	f.writes++
	if f.writeErr != nil {
		return f.writeErr
	}
	f.committed = rows
	return nil
}

func oidcSubmission() OIDCSubmission {
	return OIDCSubmission{
		Google:  repo.OAuthPresetConfig{Enabled: true, ClientID: "gid", ClientSecret: "gsec"},
		GitHub:  repo.OAuthPresetConfig{Enabled: false},
		Generic: repo.GenericOIDCConfig{Enabled: false},
	}
}

func newOIDCSettings(t *testing.T) (*OIDCSettingsService, *fakeOIDCRows) {
	t.Helper()
	rows := &fakeOIDCRows{}
	return NewOIDCSettingsService(rows), rows
}

// A submission is one decision: five rows, one transaction.
func TestApplyOIDCWritesEveryRowInOneGo(t *testing.T) {
	t.Parallel()

	svc, rows := newOIDCSettings(t)

	if err := svc.Apply(context.Background(), oidcSubmission()); err != nil {
		t.Fatalf("Apply: %v", err)
	}

	if rows.writes != 1 {
		t.Errorf("wrote %d times, want one transaction", rows.writes)
	}
	if len(rows.committed) != 5 {
		t.Errorf("committed %d rows, want all five", len(rows.committed))
	}
}

// Enabling a provider whose credentials are missing is refused, and the
// message names the provider: an admin looking at three panels needs to
// know which one they got wrong.
func TestApplyOIDCRefusesEnablingAProviderWithoutCredentials(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name string
		sub  func(*OIDCSubmission)
		want string
	}{
		{"google without a secret", func(s *OIDCSubmission) {
			s.Google = repo.OAuthPresetConfig{Enabled: true, ClientID: "gid"}
		}, "Google"},
		{"github without a client id", func(s *OIDCSubmission) {
			s.GitHub = repo.OAuthPresetConfig{Enabled: true, ClientSecret: "sec"}
		}, "GitHub"},
		{"generic without an issuer", func(s *OIDCSubmission) {
			s.Generic = repo.GenericOIDCConfig{Enabled: true, ClientID: "cid"}
		}, "Generic"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc, rows := newOIDCSettings(t)
			sub := oidcSubmission()
			tc.sub(&sub)

			err := svc.Apply(context.Background(), sub)

			if !errors.Is(err, ErrOIDCIncomplete) {
				t.Fatalf("err = %v, want ErrOIDCIncomplete so the handler answers 400", err)
			}
			if !contains(err.Error(), tc.want) {
				t.Errorf("err = %q, want it to name %s", err, tc.want)
			}
			if rows.writes != 0 {
				t.Error("a refused submission still wrote rows")
			}
		})
	}
}

// A provider left disabled needs no credentials at all — that is how an
// admin turns one off.
func TestApplyOIDCAcceptsADisabledProviderWithNothingFilledIn(t *testing.T) {
	t.Parallel()

	svc, rows := newOIDCSettings(t)
	sub := oidcSubmission()
	sub.Google = repo.OAuthPresetConfig{Enabled: false}

	if err := svc.Apply(context.Background(), sub); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if rows.writes != 1 {
		t.Error("a valid submission did not write")
	}
}

// SSO-only needs a provider somebody can sign in with, and the providers
// that count are the ones this save leaves behind. Judging the stored ones
// refused turning a provider and SSO-only on together, and let a save turn
// the last provider off with SSO-only still on.
func TestApplyOIDCJudgesForceOnlyByTheProvidersBeingSaved(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name    string
		sub     OIDCSubmission
		refused bool
	}{
		{"with a preset provider", OIDCSubmission{
			GitHub: repo.OAuthPresetConfig{Enabled: true, ClientID: "id", ClientSecret: "sec"},
		}, false},
		{"with the generic provider", OIDCSubmission{
			Generic: repo.GenericOIDCConfig{Enabled: true, ClientID: "id", IssuerURI: "https://idp.test"},
		}, false},
		{"with every provider off", OIDCSubmission{
			Google: repo.OAuthPresetConfig{ClientID: "id", ClientSecret: "sec"},
		}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc, rows := newOIDCSettings(t)
			tc.sub.ForceOnly = true

			err := svc.Apply(context.Background(), tc.sub)

			if got := errors.Is(err, ErrOIDCForceOnlyBlocked); got != tc.refused {
				t.Fatalf("err = %v, want refused = %v", err, tc.refused)
			}
			if wrote := rows.writes != 0; wrote == tc.refused {
				t.Errorf("wrote = %v after refused = %v", wrote, tc.refused)
			}
		})
	}
}

func contains(haystack, needle string) bool {
	return len(haystack) >= len(needle) && (haystack == needle ||
		len(needle) == 0 ||
		indexOf(haystack, needle) >= 0)
}

func indexOf(haystack, needle string) int {
	for i := 0; i+len(needle) <= len(haystack); i++ {
		if haystack[i:i+len(needle)] == needle {
			return i
		}
	}
	return -1
}
