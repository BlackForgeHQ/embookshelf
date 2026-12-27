import { useEffect } from "react"
import { useQueryClient } from "@tanstack/react-query"
import { toast } from "sonner"
import type { QueryKey } from "@tanstack/react-query"

import { bookdropQueryKey } from "./bookdrop"
import { shelvesQueryKey } from "./books"
import type { ShelvesPayload } from "./books"
import { collectionChanged, narrationChanged, shelvesChanged } from "./facts"
import { bookGuideQueryKey } from "./guides"
import { settingsUsersQueryKey } from "./settings"
import { paths } from "@/lib/routes"
import { useAppRouter } from "@/lib/navigation"

// Event names the server publishes. Keep the union narrow so the dispatch
// map below is exhaustive — TypeScript will catch a typo before it ships.
type RealtimeEvent =
  | "bookdrop.updated"
  | "bookdrop.cleared"
  | "users.updated"
  | "shelf.public.updated"
  | "shelf.public.removed"
  | "kindle.sent"
  | "kindle.failed"
  | "guide.updated"
  | "audiobook.updated"

type Handler = (data: string) => void

type SharedShelfPayload = { slug: string }

type KindleResultPayload = { book_id?: string; error?: string }

type ReadingGuidePayload = { bookId?: string }

function parseGuidePayload(raw: string): ReadingGuidePayload {
  try {
    return JSON.parse(raw) as ReadingGuidePayload
  } catch {
    return {}
  }
}

function parseKindlePayload(raw: string): KindleResultPayload {
  try {
    return JSON.parse(raw) as KindleResultPayload
  } catch {
    return {}
  }
}

function parseSharedShelfPayload(raw: string): SharedShelfPayload | null {
  try {
    const parsed = JSON.parse(raw) as SharedShelfPayload
    if (typeof parsed.slug === "string" && parsed.slug.length > 0) {
      return parsed
    }
  } catch {
    /* fall through */
  }
  return null
}

// useRealtime opens a single EventSource to the server's SSE stream and
// invalidates the right react-query caches when background state changes.
// The native EventSource handles reconnection on its own (exponential
// backoff, 3 s default); we only wire up teardown on unmount.
export function useRealtime() {
  const queryClient = useQueryClient()
  // The router instance, not a slice of its state. Only the
  // shared-shelf handler below needs the location, and it needs it at
  // event time — so it reads `window.location` at the moment the event
  // arrives. Subscribing to the location instead (usePathname /
  // useSearchParams) would put a value that changes on every navigation
  // into this effect's dependency array, tearing the EventSource down and
  // reopening it on each one, costing a reconnect round-trip and
  // defeating the single-connection-per-session property in
  // ARCHITECTURE.md §5.7. `router` keeps one identity for the life of the
  // app, so the effect runs exactly once.
  const router = useAppRouter()

  useEffect(() => {
    const reload = (reads: ReadonlyArray<QueryKey>) => {
      for (const queryKey of reads)
        void queryClient.invalidateQueries({ queryKey })
    }

    // Dispatch table: event name → what happened. Which reads that touches
    // is `facts.ts`'s to say, the same as for a mutation.
    const handlers: Record<RealtimeEvent, Handler> = {
      "bookdrop.updated": () => {
        reload([bookdropQueryKey, ...collectionChanged()])
      },
      // Bulk clear of imported/rejected rows — only the queue list needs
      // to refetch; books/libraries are unaffected by history deletion.
      "bookdrop.cleared": () => {
        reload([bookdropQueryKey])
      },
      "users.updated": () => {
        reload([settingsUsersQueryKey])
      },
      // A shared shelf's owner just edited it (membership, name,
      // accent). Refresh the sidebar list and any open books-on-shelf
      // query so every connected viewer sees the change in lockstep
      // (ADR-0017). The single broadcast costs O(1) on the server
      // regardless of viewer count.
      "shelf.public.updated": (raw) => {
        // A malformed payload names no shelf, and every listing reloads.
        reload(shelvesChanged(parseSharedShelfPayload(raw)?.slug))
      },
      // A shared shelf was un-published or deleted. Drop it from the
      // sidebar; if the active route happens to be displaying that
      // shelf, redirect back to /library with a toast so the viewer
      // doesn't sit on a 404 mid-page.
      "shelf.public.removed": (raw) => {
        const payload = parseSharedShelfPayload(raw)
        // The owner did this, and the sidebar follows the shelf to its
        // new address. Asked before the reload, which drops the row.
        const mine = queryClient
          .getQueryData<ShelvesPayload>(shelvesQueryKey)
          ?.shelves.some((s) => s.slug === payload?.slug && !s.ownerName)
        reload(shelvesChanged(payload?.slug))
        // Read at event time: the viewer may have navigated many times
        // since this listener was attached.
        const { pathname, search } = window.location
        const shelf = new URLSearchParams(search).get("shelf")
        if (
          payload &&
          !mine &&
          pathname.startsWith("/library") &&
          shelf === payload.slug
        ) {
          toast.info("Shared shelf is no longer available.")
          router.push(paths.library())
        }
      },
      // Send-to-Kindle runs on the queue, so the request returns 202 long
      // before the mail is away. These two events are the only feedback
      // the user gets. The server routes them to the requesting user's
      // subscriptions, so anything arriving here is ours — no filtering.
      "kindle.sent": () => {
        toast.success("Sent to Kindle.")
      },
      "kindle.failed": (raw) => {
        const { error } = parseKindlePayload(raw)
        toast.error(error ? `Send to Kindle failed: ${error}` : "Send to Kindle failed.")
      },
      // A guide finished generating. The book's detail doesn't carry it, so
      // only the guide's own key reloads. No toast, because a bulk run over
      // a thousand books would otherwise bury the screen.
      "guide.updated": (raw) => {
        const { bookId } = parseGuidePayload(raw)
        if (bookId) reload([bookGuideQueryKey(bookId)])
      },
      // A narration reached a terminal state. No toast: a run takes
      // tens of minutes and the user is rarely looking at the page it
      // finishes on.
      "audiobook.updated": (raw) => {
        const { bookId } = parseGuidePayload(raw)
        if (bookId) reload(narrationChanged(bookId))
      },
    }

    const es = new EventSource("/events", { withCredentials: true })

    // The MessageEvent.data field carries the raw JSON payload; some
    // events (bookdrop, users) ignore it, others (shelf.public.*)
    // parse it for the affected slug.
    const subscriptions: Array<[RealtimeEvent, (e: MessageEvent) => void]> = []
    for (const name of Object.keys(handlers) as Array<RealtimeEvent>) {
      const listener = (e: MessageEvent) =>
        handlers[name](typeof e.data === "string" ? e.data : "")
      es.addEventListener(name, listener as EventListener)
      subscriptions.push([name, listener])
    }

    // onerror fires on transient disconnects; the browser reconnects
    // automatically so we don't need to rebuild the source. Log-only.
    es.onerror = () => {
      // Mildly noisy during dev reconnects — keep at debug level.
      if (process.env.NODE_ENV !== "production") {
        console.debug("[realtime] EventSource error — browser will retry")
      }
    }

    return () => {
      for (const [name, listener] of subscriptions) {
        es.removeEventListener(name, listener as EventListener)
      }
      es.close()
    }
  }, [queryClient, router])
}
