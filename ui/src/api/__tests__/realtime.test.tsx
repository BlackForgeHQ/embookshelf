// @vitest-environment jsdom
// ui/src/api/__tests__/realtime.test.tsx
import type { ReactNode } from "react"
import { QueryClient, QueryClientProvider } from "@tanstack/react-query"
import { act, cleanup, renderHook, waitFor } from "@testing-library/react"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"

// --- Router double -----------------------------------------------------
//
// Mirrors the two properties the hook leans on: useRouter hands back one
// object for the lifetime of the app, and the location is read from
// `window.location` at event time. Navigation therefore changes what the
// handlers read without changing any identity React can depend on — so
// these tests navigate without re-rendering, which is precisely the case a
// location captured at subscribe time gets wrong.
const navigateSpy = vi.fn()

function navigateTo(pathname: string, search: Record<string, string> = {}) {
  const qs = new URLSearchParams(search).toString()
  window.history.pushState(null, "", qs ? `${pathname}?${qs}` : pathname)
}

const routerDouble = {
  push: navigateSpy,
  replace: vi.fn(),
}

vi.mock("next/navigation", () => ({
  useRouter: () => routerDouble,
}))

const toastInfo = vi.fn()
const toastSuccess = vi.fn()
const toastError = vi.fn()
vi.mock("sonner", () => ({
  toast: { info: toastInfo, success: toastSuccess, error: toastError },
}))

// --- EventSource double ------------------------------------------------
//
// Counts constructions, because "one connection per session" is a claim
// about how many times the constructor ran, not about what it delivered.
class FakeEventSource {
  static instances: Array<FakeEventSource> = []
  static CLOSED = 2

  readyState = 0
  onopen: (() => void) | null = null
  readonly listeners = new Map<string, Set<EventListener>>()
  closed = false
  onerror: (() => void) | null = null

  constructor(
    readonly url: string,
    readonly init?: EventSourceInit
  ) {
    FakeEventSource.instances.push(this)
  }

  addEventListener(name: string, listener: EventListener) {
    const set = this.listeners.get(name) ?? new Set<EventListener>()
    set.add(listener)
    this.listeners.set(name, set)
  }

  close() {
    this.closed = true
  }

  emit(name: string, data: string) {
    const event = new MessageEvent(name, { data })
    for (const listener of this.listeners.get(name) ?? []) {
      listener(event)
    }
  }
}

const { useRealtime } = await import("../realtime")

// One client for the mount, not one per render — useQueryClient's result is
// in the effect's dependency array, so a fresh client each render would
// re-open the connection for a reason that has nothing to do with routing.
let queryClient = new QueryClient()

function wrapper({ children }: { children: ReactNode }) {
  return (
    <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>
  )
}

function onlySource(): FakeEventSource {
  expect(FakeEventSource.instances).toHaveLength(1)
  return FakeEventSource.instances[0]!
}

beforeEach(() => {
  queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  queryClient.setQueryData(["me"], { id: "u1" })
  FakeEventSource.instances = []
  navigateSpy.mockReset()
  toastInfo.mockReset()
  toastSuccess.mockReset()
  toastError.mockReset()
  window.history.replaceState(null, "", "/")
  vi.stubGlobal("EventSource", FakeEventSource)
})

afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
})

describe("connection lifetime", () => {
  // The single-connection-per-session property from ARCHITECTURE.md §5.7.
  // A location in the subscribing effect's dependency array quietly turns
  // it into one connection per navigation.
  it("opens exactly one EventSource across multiple navigations", () => {
    const { rerender } = renderHook(() => useRealtime(), { wrapper })
    expect(FakeEventSource.instances).toHaveLength(1)

    for (const path of ["/library", "/notebook", "/book/42", "/library"]) {
      act(() => {
        navigateTo(path)
      })
      rerender()
    }

    expect(onlySource().closed).toBe(false)
  })

  it("keeps its listeners attached across navigations", () => {
    renderHook(() => useRealtime(), { wrapper })
    const es = onlySource()

    act(() => {
      navigateTo("/library", { shelf: "public:top-picks" })
    })

    // Nine events, one listener each — a teardown/resubscribe cycle would
    // still leave nine, so also assert the source itself is the original.
    expect(es.closed).toBe(false)
    expect([...es.listeners.keys()]).toHaveLength(9)
  })

  it("lasts as long as somebody is signed in", async () => {
    queryClient.setQueryData(["me"], null)
    renderHook(() => useRealtime(), { wrapper })
    expect(FakeEventSource.instances).toHaveLength(0)

    queryClient.setQueryData(["me"], { id: "u1" })
    const es = await waitFor(onlySource)
    queryClient.setQueryData(["me"], null)
    await waitFor(() => expect(es.closed).toBe(true))
  })

  it("closes the connection on unmount", () => {
    const { unmount } = renderHook(() => useRealtime(), { wrapper })
    unmount()
    expect(onlySource().closed).toBe(true)
  })
})

// The server restarted, or the laptop slept. The stream came back, or did
// not, and either way nobody was told what had happened in between.
describe("a stream that dropped", () => {
  const queueReloads = () => queryClient.getQueryState(["bookdrop"])?.isInvalidated

  beforeEach(() => {
    vi.useFakeTimers()
    queryClient.setQueryData(["bookdrop"], [])
  })
  afterEach(() => {
    vi.useRealTimers()
  })

  it("reloads once the browser has it back", () => {
    renderHook(() => useRealtime(), { wrapper })
    const es = onlySource()
    act(() => es.onopen?.())
    expect(queueReloads()).toBe(false)

    act(() => es.onerror?.())
    expect(queueReloads()).toBe(false)
    act(() => es.onopen?.())
    expect(queueReloads()).toBe(true)
    onlySource()
  })

  it("is opened again when the browser gives up, until it opens", () => {
    const { unmount } = renderHook(() => useRealtime(), { wrapper })
    const giveUp = (es: FakeEventSource) =>
      act(() => {
        es.readyState = FakeEventSource.CLOSED
        es.onerror?.()
      })

    giveUp(onlySource())
    act(() => void vi.advanceTimersByTime(5000))
    expect(FakeEventSource.instances).toHaveLength(2)
    giveUp(FakeEventSource.instances[1]!)
    act(() => void vi.advanceTimersByTime(5000))

    const third = FakeEventSource.instances[2]!
    act(() => third.onopen?.())
    expect(queueReloads()).toBe(true)
    act(() => third.emit("kindle.sent", "{}"))
    expect(toastSuccess).toHaveBeenCalledOnce()

    giveUp(third)
    unmount()
    act(() => void vi.advanceTimersByTime(5000))
    expect(FakeEventSource.instances).toHaveLength(3)
  })
})

describe("shared-shelf handlers", () => {
  // The two handlers that need the location need it at *event* time. A
  // location captured when the effect subscribed is the location the user
  // was on when the session started, not the one they are on now.
  it("redirects when the removed shelf is the one the viewer navigated to", () => {
    renderHook(() => useRealtime(), { wrapper })
    const es = onlySource()

    act(() => {
      navigateTo("/library", { shelf: "public:top-picks" })
    })

    act(() => {
      es.emit(
        "shelf.public.removed",
        JSON.stringify({ slug: "public:top-picks" })
      )
    })

    expect(toastInfo).toHaveBeenCalledOnce()
    expect(navigateSpy).toHaveBeenCalledWith("/library", undefined)
  })

  // They stopped sharing it, and the sidebar takes them to its new address.
  it("leaves the shelf's own owner where they are", () => {
    const shelf = { slug: "public:top-picks", ownerName: "" }
    queryClient.setQueryData(["shelves"], { shelves: [shelf], unshelvedCount: 0 })
    navigateTo("/library", { shelf: shelf.slug })
    renderHook(() => useRealtime(), { wrapper })

    act(() => {
      onlySource().emit("shelf.public.removed", JSON.stringify({ slug: shelf.slug }))
    })

    expect(toastInfo).not.toHaveBeenCalled()
    expect(navigateSpy).not.toHaveBeenCalled()
  })

  it("does not redirect a viewer who has navigated away from that shelf", () => {
    navigateTo("/library", { shelf: "public:top-picks" })
    renderHook(() => useRealtime(), { wrapper })
    const es = onlySource()

    act(() => {
      navigateTo("/notebook")
    })

    act(() => {
      es.emit(
        "shelf.public.removed",
        JSON.stringify({ slug: "public:top-picks" })
      )
    })

    expect(navigateSpy).not.toHaveBeenCalled()
  })

  it("does not redirect when a different shared shelf is removed", () => {
    renderHook(() => useRealtime(), { wrapper })
    const es = onlySource()

    act(() => {
      navigateTo("/library", { shelf: "public:top-picks" })
    })

    act(() => {
      es.emit(
        "shelf.public.removed",
        JSON.stringify({ slug: "public:staff-reads" })
      )
    })

    expect(navigateSpy).not.toHaveBeenCalled()
  })
})

// Every viewer gets the event, so it must not reload the listing of a viewer
// who is looking at something else.
it("reloads only the changed shared shelf's own listing", () => {
  const [changed, other] = ["public:top-picks", "to-read"].map((shelf) => ["books", { shelf }])
  for (const key of [changed!, other!, ["shelves"]]) queryClient.setQueryData(key, {})
  renderHook(() => useRealtime(), { wrapper })

  act(() => {
    onlySource().emit("shelf.public.updated", JSON.stringify({ slug: "public:top-picks" }))
  })

  const marked = (key: ReadonlyArray<unknown>) => queryClient.getQueryState(key)?.isInvalidated
  expect([marked(changed!), marked(other!), marked(["shelves"])]).toEqual([true, false, true])
})

describe("book-scoped artifact events (#349)", () => {
  // The events must bust the keys the panels actually read. The old
  // handlers invalidated ["book", id] alone — which the guide and
  // narration panels never read, so a finished guide or narration
  // never appeared without a manual refresh, while the guide panel's
  // comment claimed the opposite.
  it("guide.updated invalidates the guide query key", () => {
    renderHook(() => useRealtime(), { wrapper })
    const es = onlySource()
    const spy = vi.spyOn(queryClient, "invalidateQueries")

    act(() => {
      es.emit("guide.updated", JSON.stringify({ bookId: "b1" }))
    })

    const keys = spy.mock.calls.map((c) => JSON.stringify(c[0]?.queryKey))
    expect(keys).toContain(JSON.stringify(["book-guide", "b1"]))
  })

  it("audiobook.updated invalidates the narration key and the book detail", () => {
    renderHook(() => useRealtime(), { wrapper })
    const es = onlySource()
    const spy = vi.spyOn(queryClient, "invalidateQueries")

    act(() => {
      es.emit("audiobook.updated", JSON.stringify({ bookId: "b1" }))
    })

    const keys = spy.mock.calls.map((c) => JSON.stringify(c[0]?.queryKey))
    expect(keys).toContain(JSON.stringify(["book-audiobook", "b1"]))
    expect(keys).toContain(JSON.stringify(["book", "b1"]))
  })
})
