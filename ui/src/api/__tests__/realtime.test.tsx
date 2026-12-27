// @vitest-environment jsdom
// ui/src/api/__tests__/realtime.test.tsx
import type { ReactNode } from "react"
import { QueryClient, QueryClientProvider } from "@tanstack/react-query"
import { act, renderHook } from "@testing-library/react"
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

  readonly listeners = new Map<string, Set<EventListener>>()
  closed = false
  onerror: ((e: Event) => void) | null = null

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

  removeEventListener(name: string, listener: EventListener) {
    this.listeners.get(name)?.delete(listener)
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
  FakeEventSource.instances = []
  navigateSpy.mockReset()
  toastInfo.mockReset()
  toastSuccess.mockReset()
  toastError.mockReset()
  window.history.replaceState(null, "", "/")
  vi.stubGlobal("EventSource", FakeEventSource)
})

afterEach(() => {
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

  it("closes the connection and detaches listeners on unmount", () => {
    const { unmount } = renderHook(() => useRealtime(), { wrapper })
    const es = onlySource()
    unmount()

    expect(es.closed).toBe(true)
    for (const set of es.listeners.values()) {
      expect(set.size).toBe(0)
    }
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
