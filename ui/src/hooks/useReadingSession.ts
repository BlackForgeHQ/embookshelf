import { useCallback, useEffect, useRef, useState } from "react"
import { useQueryClient } from "@tanstack/react-query"

import type { AuthUser } from "@/api/auth"
import type { BookDetail } from "@/api/books"
import type { ApiError } from "@/api/client"
import type { Locator } from "@/lib/locator"
import { meQueryKey } from "@/api/auth"
import { bookQueryKey, updateProgress } from "@/api/books"
import { bookChanged } from "@/api/facts"
import { dropPosition, holdPosition, worthHolding } from "@/lib/heldPositions"
import { encodeLocator } from "@/lib/locator"
import { renditionForLocator, resumeFieldFor } from "@/lib/resume"
import { paths } from "@/lib/routes"
import { useAppRouter } from "@/lib/navigation"

/**
 * Whether the book opened. A failure to open is final: the renderer has
 * nothing to show, and leaving is the only way on.
 */
export type ReadingPhase = "opening" | "open" | "failed"

/**
 * How far through the book the reader is (0-1), and where that is. `at`
 * is null until there is a place to point at.
 */
export type ReadingPosition<TAt extends Locator = Locator> = {
  progress: number
  at: TAt | null
}

/** A position waiting to be written. */
type PendingPosition = { progress: number; at: Locator }

export type UseReadingSessionOptions<TAt extends Locator> = {
  /** The book being read. Writes and the exit route both key off it. */
  bookId: string
  /**
   * Where the book was left. Required, because it is what the shell shows
   * until the renderer knows better, and a shell that made up its own
   * answer is how a half-read book came to open on an empty bar (#472).
   * Read once, when the sitting begins; `start` is what became of it.
   */
  saved: ReadingPosition<TAt>
  /**
   * How long to hold a position before writing. Readers emit progress far
   * faster than it's worth writing: page turns land every few seconds,
   * audio timeupdate fires several times a second.
   */
  debounceMs?: number
}

/** The window for a reader whose positions arrive a page turn at a time. */
export const PAGE_DEBOUNCE_MS = 600

/**
 * The window for a reader that reports continuously. Longer because the
 * positions are worth less individually — a second of audio either way
 * is not a place in the book anyone can point at — and because the
 * ceiling below, not this, is what bounds the loss.
 */
export const CONTINUOUS_DEBOUNCE_MS = 5000

/**
 * The longest a position is held while progress keeps arriving.
 *
 * The debounce restarts on every call, which is right for page turns —
 * they land seconds apart, so the window elapses normally. Audio reports
 * progress several times a second, so the window was cancelled and
 * restarted faster than it could ever fire and the debounce was
 * effectively infinite: only an explicit flush wrote anything (#204).
 *
 * Twenty seconds is the most a continuously-reporting reader can lose to
 * a crash, and it is far enough above the audio window that a settling
 * reader still writes on the debounce rather than on the ceiling.
 */
const MAX_HOLD_MS = 20_000

/**
 * useReadingSession is one sitting with a book: whether it opened, where
 * the reader is, and when that is written.
 *
 * A shell passes on what its renderer says — `opened`, `fail`, `report` —
 * and shows `phase` and `position`. It does not mirror either, hold a
 * timer, encode a token, call the API, or watch for the session ending:
 * those were the contract this module used to *document* for its callers,
 * and a contract restated at four call sites is one the interface is not
 * carrying (#205).
 *
 * The renderer opens at `start`, which does not change for the whole
 * sitting. The book's own saved position does, because this module moves it:
 * a write goes to the server and to the app's cached copy of the book, so
 * the next sitting starts where this one stopped.
 *
 * The state lasts one mount: another book is another session, which the
 * reader route's `key` sees to.
 *
 * Every way a session can end is handled here:
 *
 *   - **exit** — the user leaves the reader; writes, then navigates
 *   - **settle** — the reader stops moving without leaving (playback
 *     pausing is the only caller today)
 *   - **backgrounding** — visibilitychange and pagehide
 *   - **unmount** — the backstop, which fires mid-teardown and is why
 *     exit does not rely on it
 *
 * A write the server did not take is held in the browser and sent again when
 * the reader next signs in or opens the app (`heldPositions`).
 */
export function useReadingSession<TAt extends Locator>({
  bookId,
  saved,
  debounceMs = PAGE_DEBOUNCE_MS,
}: UseReadingSessionOptions<TAt>) {
  const router = useAppRouter()
  const queryClient = useQueryClient()

  const [phase, setPhase] = useState<ReadingPhase>("opening")
  const [start] = useState(saved.at)
  const [position, setPosition] = useState<ReadingPosition>(saved)
  // The same position, for `report` to read without changing identity.
  const positionRef = useRef<ReadingPosition>(saved)

  const pendingRef = useRef<PendingPosition | null>(null)
  const timerRef = useRef<number | null>(null)
  // Fires MAX_HOLD_MS after the first still-unwritten position and is
  // deliberately not restarted by later ones, so a reader that never
  // settles cannot hold a position indefinitely.
  const ceilingRef = useRef<number | null>(null)

  // Held in a ref so the returned callbacks keep a stable identity: the
  // shells pass them straight into child reader props, and a fresh
  // function each render would retrigger those children's effects on
  // every page turn. Reading through the ref also means a position
  // reported after a book change cannot post to the book the hook
  // mounted with.
  const bookRef = useRef(bookId)
  useEffect(() => {
    bookRef.current = bookId
  }, [bookId])

  const cancelTimer = useCallback(() => {
    if (timerRef.current !== null) {
      window.clearTimeout(timerRef.current)
      timerRef.current = null
    }
  }, [])

  const cancelCeiling = useCallback(() => {
    if (ceilingRef.current !== null) {
      window.clearTimeout(ceilingRef.current)
      ceilingRef.current = null
    }
  }, [])

  // Whose sitting this is. Kept, because when a write is refused for want of
  // a session the app has already forgotten who was signed in.
  const [userId] = useState(
    () => queryClient.getQueryData<AuthUser | null>(meQueryKey)?.id
  )

  // Whether the reader is still on screen when a write lands.
  const mountedRef = useRef(false)

  /**
   * Writes any held position now. No-op when nothing is pending, which
   * is what makes every exit below safe to fire more than once.
   */
  const write = useCallback(() => {
    cancelTimer()
    cancelCeiling()
    const snapshot = pendingRef.current
    pendingRef.current = null
    if (!snapshot) return

    const id = bookRef.current
    const { progress, at } = snapshot
    const token = encodeLocator(at)
    // The cached book first: whatever opens it next may not wait for the
    // server.
    queryClient.setQueryData<BookDetail>(
      bookQueryKey(id),
      (book) =>
        book && {
          ...book,
          progress,
          [resumeFieldFor(renditionForLocator(at))]: token,
        }
    )
    const sentAt = Date.now()
    const refused = (err: ApiError) => {
      if (userId && worthHolding(err))
        holdPosition(userId, id, { progress, token, at: sentAt })
    }
    void updateProgress(id, progress, token).then(() => {
      if (userId) dropPosition(userId, id, sentAt)
      // Everything else that shows how far a book is read, and the book
      // itself, for a page that reloaded it while the write was on its way.
      // Only marked while the book is being read, or every page turn would
      // fetch it.
      const refetchType = mountedRef.current ? "none" : "active"
      for (const queryKey of bookChanged(id))
        void queryClient.invalidateQueries({ queryKey, refetchType })
    }, refused)
  }, [cancelCeiling, cancelTimer, queryClient, userId])

  /** The renderer has the book and can show it. */
  const opened = useCallback(() => setPhase("open"), [])

  /**
   * The renderer could not open the book. Only while opening: once it is
   * open, a page image that fails to load is that page's problem and not
   * a reason to take the book away.
   */
  const fail = useCallback(
    () => setPhase((p) => (p === "opening" ? "failed" : p)),
    []
  )

  /**
   * Records where the reader is, replacing any position still waiting,
   * and restarts the window. Latest-wins: a reader that emits five
   * positions while the user flicks through pages should write the one
   * they stopped on.
   *
   * Null progress is a renderer that knows the place but not yet how far
   * through it is; the last known progress stands, shown and written.
   */
  const report = useCallback(
    (progress: number | null, at: Locator) => {
      const next = { progress: progress ?? positionRef.current.progress, at }
      positionRef.current = next
      setPosition(next)
      pendingRef.current = next

      // Latest-wins, but not for longer than the ceiling. The debounce
      // restarts on every call; this one does not, which is what makes
      // it reachable for a reader reporting faster than the window.
      if (ceilingRef.current === null) {
        ceilingRef.current = window.setTimeout(write, MAX_HOLD_MS)
      }
      cancelTimer()
      timerRef.current = window.setTimeout(write, debounceMs)
    },
    [cancelTimer, debounceMs, write]
  )

  /**
   * The reader stopped moving but the session continues — playback
   * pausing. Writes now rather than waiting out a window the reader will
   * no longer close.
   */
  const settle = write

  /** Leaves the reader for the book page, writing the position first. */
  const exit = useCallback(() => {
    write()
    router.push(paths.book(bookRef.current))
  }, [router, write])

  // The exits that are not the shell's to see. Left to callers before,
  // and implemented by none of them, so a mobile listener who swiped the
  // browser away lost the session: unmount effects do not run on a tab
  // kill (#204).
  useEffect(() => {
    const onHide = () => {
      if (document.visibilityState === "hidden") write()
    }
    // pagehide as well as visibilitychange: iOS Safari has historically
    // fired one without the other, and a duplicate write is a no-op.
    document.addEventListener("visibilitychange", onHide)
    window.addEventListener("pagehide", write)
    return () => {
      document.removeEventListener("visibilitychange", onHide)
      window.removeEventListener("pagehide", write)
    }
  }, [write])

  // Backstop for a session too short to close a single debounce window.
  // `write` keeps one identity for the life of the mount, so this runs on
  // unmount only.
  useEffect(() => {
    mountedRef.current = true
    return () => {
      mountedRef.current = false
      write()
    }
  }, [write])

  return { phase, start, position, opened, fail, report, settle, exit }
}
