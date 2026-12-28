// SPDX-License-Identifier: AGPL-3.0-or-later

package handler

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"go.opentelemetry.io/otel"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/blackforge/embookshelf/internal/config"
)

// A reset or invite token in a log line or a span is a way into the account
// for whoever reads them.
func TestQuerySecretsStayOutOfLogsAndSpans(t *testing.T) {
	gin.SetMode(gin.TestMode)

	var log bytes.Buffer
	prevLog, prevTP := gin.DefaultWriter, otel.GetTracerProvider()
	t.Cleanup(func() {
		gin.DefaultWriter = prevLog
		otel.SetTracerProvider(prevTP)
	})
	gin.DefaultWriter = &log
	spans := tracetest.NewSpanRecorder()
	otel.SetTracerProvider(sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(spans)))

	engine := (&Handler{cfg: config.Config{
		AllowedOrigins: []string{"http://localhost:5173"},
		OTELEnabled:    true,
	}}).Engine()

	targets := []string{
		"/reset?token=s3cret",
		"/accept-invite?token=s3cret",
		"/api/v1/auth/password-reset/verify?token=s3cret",
		"/api/v1/auth/oidc/callback?code=s3cret&state=s3cret",
	}
	for _, target := range targets {
		engine.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, target, nil))
		path, _, _ := strings.Cut(target, "?")
		if !strings.Contains(log.String(), path) {
			t.Errorf("%s was not logged at all", path)
		}
	}

	if strings.Contains(log.String(), "s3cret") {
		t.Errorf("request log carries a secret:\n%s", log.String())
	}
	if got := len(spans.Ended()); got != len(targets) {
		t.Fatalf("recorded %d spans, want %d", got, len(targets))
	}
	for _, s := range spans.Ended() {
		for _, a := range s.Attributes() {
			if strings.Contains(a.Value.String(), "s3cret") {
				t.Errorf("span %q carries a secret in %s", s.Name(), a.Key)
			}
		}
	}
}
