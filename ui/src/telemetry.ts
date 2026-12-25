// Browser OpenTelemetry wiring: spans for document load, user interactions
// (clicks), and fetch calls (incl. traceparent propagation to the Go API
// so browser spans link to backend spans in Grafana/Tempo).
//
// Gated by NEXT_PUBLIC_OTEL_ENABLED so the bundle keeps the SDK tree-shakeable
// for production builds that don't need it. Call setupTelemetry() once,
// as early as possible in the client entry.

import { context as otelContext, propagation, trace } from "@opentelemetry/api"
import { ZoneContextManager } from "@opentelemetry/context-zone"
import {
  CompositePropagator,
  W3CBaggagePropagator,
  W3CTraceContextPropagator,
} from "@opentelemetry/core"
import { BatchSpanProcessor, TracerProvider } from "@opentelemetry/sdk-trace"
import { OTLPTraceExporter } from "@opentelemetry/exporter-trace-otlp-http"
import { resourceFromAttributes } from "@opentelemetry/resources"
import {
  ATTR_SERVICE_NAME,
  ATTR_SERVICE_VERSION,
} from "@opentelemetry/semantic-conventions"
import { registerInstrumentations } from "@opentelemetry/instrumentation"
import { DocumentLoadInstrumentation } from "@opentelemetry/instrumentation-document-load"
import { FetchInstrumentation } from "@opentelemetry/instrumentation-fetch"
import { UserInteractionInstrumentation } from "@opentelemetry/instrumentation-user-interaction"

let initialized = false

export function setupTelemetry() {
  if (initialized) return
  if (typeof window === "undefined") return

  const enabled = process.env.NEXT_PUBLIC_OTEL_ENABLED === "true"
  if (!enabled) return

  // Same-origin /v1/traces so the Next dev server and the Go server (prod) can
  // forward to the collector without running into CORS. See next.config.ts
  // for the dev proxy target.
  const endpoint = process.env.NEXT_PUBLIC_OTEL_OTLP_ENDPOINT || "/v1/traces"
  const serviceName =
    process.env.NEXT_PUBLIC_OTEL_SERVICE_NAME || "embookshelf-frontend"

  const resource = resourceFromAttributes({
    [ATTR_SERVICE_NAME]: serviceName,
    [ATTR_SERVICE_VERSION]: process.env.NEXT_PUBLIC_APP_VERSION || "dev",
    "deployment.environment": process.env.NODE_ENV,
  })

  const provider = new TracerProvider({
    resource,
    spanProcessors: [
      new BatchSpanProcessor({
        exporter: new OTLPTraceExporter({ url: endpoint }),
      }),
    ],
  })

  // sdk-trace has no provider.register(); these are the globals it set.
  trace.setGlobalTracerProvider(provider)
  propagation.setGlobalPropagator(
    new CompositePropagator({
      propagators: [
        new W3CTraceContextPropagator(),
        new W3CBaggagePropagator(),
      ],
    })
  )
  otelContext.setGlobalContextManager(new ZoneContextManager().enable())

  registerInstrumentations({
    instrumentations: [
      new DocumentLoadInstrumentation(),
      new UserInteractionInstrumentation(),
      new FetchInstrumentation({
        // Inject traceparent into outbound API calls so browser→server
        // spans stitch together in Tempo.
        propagateTraceHeaderCorsUrls: [/.*/],
        clearTimingResources: true,
      }),
    ],
  })

  // Handy in the console when debugging: `window.__otel.tracer.startSpan(...)`.
  ;(window as unknown as { __otel?: unknown }).__otel = {
    provider,
    tracer: trace.getTracer(serviceName),
    context: otelContext,
  }

  initialized = true
}
