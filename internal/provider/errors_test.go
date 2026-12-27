// SPDX-License-Identifier: AGPL-3.0-or-later

package provider

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"
)

// A provider's error is stored, logged and shown in the browser. Whatever
// goes wrong upstream, no adapter's error may carry its configured secret or
// the address it was calling.
func TestNoAdaptersErrorCarriesItsSecretOrAddress(t *testing.T) {
	const secret = "sekret-value"
	upstream := errors.New("connection refused")
	for _, info := range Catalog {
		t.Run(string(info.ID), func(t *testing.T) {
			p := Build(info.ID)
			config := map[string]string{}
			for _, key := range SecretConfigKeys(p) {
				config[key] = secret
			}
			if c, ok := p.(Configurable); ok {
				raw, _ := json.Marshal(config)
				if err := c.Configure(raw); err != nil {
					t.Fatalf("Configure: %v", err)
				}
			} else if len(config) > 0 {
				t.Fatal("declares secrets and cannot be configured")
			}

			asked := false
			client := reflect.ValueOf(p).Elem().FieldByName("Client").Interface().(*http.Client)
			client.Transport = roundTripperFunc(func(*http.Request) (*http.Response, error) {
				asked = true
				return nil, upstream
			})
			_, err := p.Search(context.Background(), Query{Title: "Dune", Author: "Frank Herbert", ISBN: "9780441172719"})
			if !asked {
				return // Amazon guesses an address and never calls it
			}
			if !errors.Is(err, upstream) {
				t.Errorf("err = %v, want the cause kept", err)
			}
			for _, leak := range []string{secret, "://", "Dune"} {
				if strings.Contains(err.Error(), leak) {
					t.Errorf("err = %q, which carries %q", err, leak)
				}
			}
		})
	}
}

// An upstream that keeps failing is reported by its status, not by the
// request that ran out of tries.
func TestAFailingUpstreamIsReportedByItsStatus(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer srv.Close()
	req, err := http.NewRequest(http.MethodGet, srv.URL+"/?key=sekret-value", nil)
	if err != nil {
		t.Fatal(err)
	}
	_, err = do(NewResilientClient("google_books", 1000, 100), req)
	if err == nil || !strings.Contains(err.Error(), "503") || strings.Contains(err.Error(), "sekret-value") {
		t.Errorf("err = %v, want the status and no key", err)
	}
	var withURL *url.Error
	if errors.As(err, &withURL) {
		t.Errorf("err still wraps the request: %v", withURL)
	}
}
