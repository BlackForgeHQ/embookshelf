import { useEffect } from "react"
import { useQueryClient } from "@tanstack/react-query"
import { toast } from "sonner"
import type { QueryKey } from "@tanstack/react-query"

import { meQuery, meQueryKey } from "./auth"
import { bookdropQueryKey } from "./bookdrop"
import { shelvesQueryKey } from "./books"
import type { ShelvesPayload } from "./books"
import { collectionChanged, narrationChanged, shelvesChanged } from "./facts"
import { bookGuideQueryKey } from "./guides"
import { useApiQuery } from "./query"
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

// How long to wait before opening the stream anew once the browser has given
// up on it.
const REOPEN_MS = 5000

// useRealtime keeps a single EventSource to the server's SSE stream open for
// as long as somebody is signed in, whatever page they are on, and
// invalidates the right react-query caches when background state changes.
//
// The browser reconnects a dropped stream by itself, but gives up for good on
// one that is answered with anything but a stream: a proxy's 502 while the
// server restarts, or a 401. Such a stream is opened again here.
//
// Nothing that happened while it was down is sent again, so each time it
// comes back everything on screen reloads, and the rest is marked.
export function useRealtime() {
  const queryClient = useQueryClient()
  // Only watched. <SignedIn> and the login page are the ones that ask.
  const userId = useApiQuery(meQuery, { enabled: false }).data?.id
  // The router instance, not a slice of its state. Only the
  // shared-shelf handler below needs the location, and it needs it at
  // event time — so it reads `window.location` at the moment the event
  // arrives. Subscribing to the location instead (usePathname /
  // useSearchParams) would put a value that changes on every navigation
  // into this effect's dependency array, tearing the EventSource down and
  // reopening it on each one, costing a reconnect round-trip and
  // defeating the single-connection-per-session property in
  // ARCHITECTURE.md §5.7. `router` keeps one identity for the life of the
  // app, so the effect runs once for each person who signs in.
  const router = useAppRouter()

  useEffect(() => {
    if (!userId) return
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

    let es: EventSource
    let retry: number | undefined
    let missed = false

    const connect = () => {
      es = new EventSource("/events", { withCredentials: true })

      // The MessageEvent.data field carries the raw JSON payload; some
      // events (bookdrop, users) ignore it, others (shelf.public.*)
      // parse it for the affected slug.
      for (const name of Object.keys(handlers) as Array<RealtimeEvent>) {
        es.addEventListener(name, (e: MessageEvent) =>
          handlers[name](typeof e.data === "string" ? e.data : "")
        )
      }

      es.onopen = () => {
        if (missed) void queryClient.invalidateQueries()
        missed = false
      }

      es.onerror = () => {
        missed = true
        if (es.readyState !== EventSource.CLOSED) return
        window.clearTimeout(retry)
        retry = window.setTimeout(() => {
          // It does not say why. If the session is over, this finds out, and
          // signing out closes the stream.
          void queryClient.invalidateQueries({ queryKey: meQueryKey })
          connect()
        }, REOPEN_MS)
      }
    }
    connect()

    return () => {
      window.clearTimeout(retry)
      es.close()
    }
  }, [queryClient, router, userId])
}
