// SPDX-License-Identifier: AGPL-3.0-or-later

package telemetry

import (
	"encoding/pem"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"go.opentelemetry.io/contrib/bridges/otelslog"
	"go.opentelemetry.io/otel/sdk/resource"
)

// The endpoint is a base URL: each signal posts to its own path under it,
// over the scheme it names. Insecure is on throughout because it is the
// default, and must not downgrade an https collector.
func TestHTTPExportersPostUnderTheBaseURL(t *testing.T) {
	for _, tc := range []struct {
		name, base string
		tls        bool
		want       []string
	}{
		{"root", "", false, []string{"/v1/traces", "/v1/metrics", "/v1/logs"}},
		{"trailing slash", "/", false, []string{"/v1/traces", "/v1/metrics", "/v1/logs"}},
		{"prefix over https", "/otlp", true, []string{"/otlp/v1/traces", "/otlp/v1/metrics", "/otlp/v1/logs"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			check := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			got := make(chan string, 10)
			srv := httptest.NewUnstartedServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
				got <- r.URL.Path
			}))
			if tc.tls {
				srv.StartTLS()
				ca := filepath.Join(t.TempDir(), "ca.pem")
				check(os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}), 0o600))
				t.Setenv("OTEL_EXPORTER_OTLP_CERTIFICATE", ca)
			} else {
				srv.Start()
			}
			defer srv.Close()

			ctx, res := t.Context(), resource.Empty()
			cfg := Config{Endpoint: srv.URL + tc.base, Protocol: "http/protobuf", Insecure: true, SampleRatio: 1}

			tp, err := newTracerProvider(ctx, cfg, res)
			check(err)
			_, span := tp.Tracer("t").Start(ctx, "s")
			span.End()
			check(tp.Shutdown(ctx))

			mp, err := newMeterProvider(ctx, cfg, res)
			check(err)
			counter, err := mp.Meter("t").Int64Counter("c")
			check(err)
			counter.Add(ctx, 1)
			check(mp.Shutdown(ctx))

			lp, err := newLoggerProvider(ctx, cfg, res)
			check(err)
			slog.New(otelslog.NewHandler("t", otelslog.WithLoggerProvider(lp))).Info("m")
			check(lp.Shutdown(ctx))

			close(got)
			var paths []string
			for p := range got {
				paths = append(paths, p)
			}
			if !slices.Equal(paths, tc.want) {
				t.Errorf("paths = %q, want %q", paths, tc.want)
			}
		})
	}
}
