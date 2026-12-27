"use client"

import { useEffect, useState } from "react"
import type { ReactNode } from "react"

import { useRealtime } from "@/api/realtime"
import { instanceSummaryQuery } from "@/api/settings"
import { useApiQuery } from "@/api/query"
import { CommandPalette } from "@/components/CommandPalette"
import { AppSidebar } from "@/components/Sidebar"
import { ShelfDraftProvider } from "@/components/ShelfDraftProvider"
import { SignedIn } from "@/components/SignedIn"
import { SidebarInset, SidebarProvider } from "@/components/ui/sidebar"
import { TooltipProvider } from "@/components/ui/tooltip"
import { volumes } from "@/lib/format"

// Route-group layout: every in-app screen (dashboard, library, book detail,
// bookdrop, settings, notebook, metadata editor) renders inside this shell
// with the sidebar on the left and the persistent status bar at the bottom.
// The reader is intentionally OUTSIDE this group — it's a full-screen
// takeover.
//
// Nothing in the group renders until <SignedIn> knows who is there.
export default function AuthedLayout({ children }: { children: ReactNode }) {
  return (
    <SignedIn>
      <AppLayout>{children}</AppLayout>
    </SignedIn>
  )
}

function AppLayout({ children }: { children: ReactNode }) {
  // Only runs inside the authed shell — <SignedIn> redirects a signed-out
  // visitor before this mounts, so the EventSource never fires without a
  // valid session cookie.
  useRealtime()

  const [paletteOpen, setPaletteOpen] = useState(false)

  useEffect(() => {
    function onKey(e: KeyboardEvent) {
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === "k") {
        e.preventDefault()
        setPaletteOpen((prev) => !prev)
      }
    }
    function onCustom() {
      setPaletteOpen(true)
    }
    window.addEventListener("keydown", onKey)
    window.addEventListener("embookshelf:open-command", onCustom)
    return () => {
      window.removeEventListener("keydown", onKey)
      window.removeEventListener("embookshelf:open-command", onCustom)
    }
  }, [])

  return (
    <TooltipProvider delayDuration={100}>
      <ShelfDraftProvider>
        <SidebarProvider className="h-screen overflow-hidden">
          <AppSidebar />
          <SidebarInset className="min-h-0 overflow-hidden">
            <div className="main-content">{children}</div>
            <StatusBar />
          </SidebarInset>
          <CommandPalette open={paletteOpen} onOpenChange={setPaletteOpen} />
        </SidebarProvider>
      </ShelfDraftProvider>
    </TooltipProvider>
  )
}

function StatusBar() {
  // Counts come from /api/v1/instance alongside version+mode; the endpoint
  // is cheap (single COUNT(*) per library), and its spec says how long the
  // answer keeps.
  const instance = useApiQuery(instanceSummaryQuery)

  const version = instance.data?.version ?? "…"
  const libCount = instance.data?.libraries
  const bookCount = instance.data?.books

  const catalog =
    libCount != null && bookCount != null
      ? `${libCount} ${libCount === 1 ? "library" : "libraries"} · ${volumes(bookCount)}`
      : null

  return (
    <div className="status-bar">
      <span className="status-dot green" />
      <span>embookshelf {version}</span>
      {catalog && (
        <>
          <span>·</span>
          <span>{catalog}</span>
        </>
      )}
      <div className="grow" />
    </div>
  )
}
