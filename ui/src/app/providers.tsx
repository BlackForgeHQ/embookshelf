"use client"

import { useEffect, useState } from "react"
import { QueryClient, QueryClientProvider } from "@tanstack/react-query"
import type { ReactNode } from "react"

import { meQueryKey } from "@/api/auth"
import { onSignedOut } from "@/api/client"
import { useRealtime } from "@/api/realtime"
import { Toaster } from "@/components/ui/sonner"
import { setupTelemetry } from "@/telemetry"

// Initialize browser OTel as early as possible — document-load spans need
// the provider registered before the 'load' event fires to capture
// resource timings. setupTelemetry() is a no-op outside the browser, so
// the static prerender passes through it untouched.
setupTelemetry()

export function Providers({ children }: { children: ReactNode }) {
  const [queryClient] = useState(
    () =>
      new QueryClient({
        defaultOptions: {
          queries: { staleTime: 30_000, refetchOnWindowFocus: false },
        },
      })
  )
  // A session can end under any request, not only the one that asks who is
  // signed in. The gate in <SignedIn> watches this key and takes it from here.
  useEffect(
    () => onSignedOut(() => queryClient.setQueryData(meQueryKey, null)),
    [queryClient]
  )
  return (
    <QueryClientProvider client={queryClient}>
      <Realtime />
      {children}
      <Toaster position="bottom-right" />
    </QueryClientProvider>
  )
}

// Up here and not in a layout: the reader has a layout of its own, and
// opening a book is no reason to stop hearing from the server.
function Realtime() {
  useRealtime()
  return null
}
