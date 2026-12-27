// @vitest-environment jsdom
import { act, cleanup, render, screen, waitFor } from "@testing-library/react"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"

import { Providers } from "@/app/providers"
import { SignedIn } from "@/components/SignedIn"
import { useReadingSession } from "@/hooks/useReadingSession"

const router = { push: vi.fn(), replace: vi.fn() }
vi.mock("next/navigation", () => ({ useRouter: () => router }))
vi.mock("@/telemetry", () => ({ setupTelemetry: () => undefined }))

const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), { status })

// The server: who is signed in, whether it answers, and what it was sent.
let user: { id: string } | null
let down: boolean
let sent: Array<{ book: string; resumeCfi: string; ageSeconds?: number }>

/** A reader, as far as the session goes. */
let report: (page: number) => void
function Book() {
  const session = useReadingSession({
    bookId: "b1",
    saved: { progress: 0, at: { kind: "page", page: 1 } },
    debounceMs: 0,
  })
  report = (page) => session.report(page / 100, { kind: "page", page })
  return <p>the book</p>
}

const open = () =>
  render(
    <Providers>
      <SignedIn>
        <Book />
      </SignedIn>
    </Providers>
  )

const turnTo = async (page: number) => {
  act(() => report(page))
  // The debounce, the request and its answer.
  await act(() => new Promise((r) => setTimeout(r, 20)))
}

/** The live updates. Open on every page behind the gate, the reader too. */
const stream = { opened: 0, open: 0 }
class FakeEventSource {
  constructor() {
    stream.opened++
    stream.open++
  }
  addEventListener() {}
  close() {
    stream.open--
  }
}

beforeEach(() => {
  stream.opened = stream.open = 0
  vi.stubGlobal("EventSource", FakeEventSource)
  user = { id: "u1" }
  down = false
  sent = []
  localStorage.clear()
  router.replace.mockClear()
  window.history.replaceState(null, "", "/read/b1")
  vi.stubGlobal("fetch", (url: string, init?: RequestInit) => {
    if (down) return Promise.reject(new TypeError("Failed to fetch"))
    if (!user) return Promise.resolve(json({ error: "authentication required" }, 401))
    if (url.endsWith("/me")) return Promise.resolve(json({ user }))
    sent.push({ book: url, ...JSON.parse(String(init?.body)) })
    return Promise.resolve(new Response(null, { status: 204 }))
  })
})
afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
})

describe("a session that ends under an open book", () => {
  // It used to go on as if nothing had happened, and every page turned after
  // that was lost.
  it("asks to sign in, and saves the place once somebody has", async () => {
    open()
    await screen.findByText("the book")
    await turnTo(5)
    expect(sent).toHaveLength(1)
    expect(stream).toEqual({ opened: 1, open: 1 })

    user = null
    await turnTo(9)
    expect(stream.open).toBe(0)
    expect(screen.queryByText("the book")).toBeNull()
    expect(router.replace.mock.calls[0]?.[0]).toBe("/login?next=%2Fread%2Fb1")
    expect(sent).toHaveLength(1)

    // Somebody else signs in on this browser: not their place.
    cleanup()
    user = { id: "u2" }
    open()
    await screen.findByText("the book")
    expect(sent).toHaveLength(1)

    cleanup()
    user = { id: "u1" }
    open()
    await screen.findByText("the book")
    // Before the book opened, and marked as having come late.
    expect(sent[1]).toMatchObject({ book: "/api/v1/books/b1/progress", resumeCfi: "page:9" })
    expect(sent[1]?.ageSeconds).toBeGreaterThan(0)

    cleanup()
    open()
    await screen.findByText("the book")
    expect(sent).toHaveLength(2)
  })
})

describe("a server out of reach", () => {
  it("keeps the book open and the place, until a later one is saved", async () => {
    open()
    await screen.findByText("the book")
    down = true
    await turnTo(5)
    expect(screen.getByText("the book")).toBeTruthy()
    expect(localStorage).toHaveLength(1)

    down = false
    await turnTo(6)
    await waitFor(() => expect(localStorage).toHaveLength(0))
    expect(sent.map((s) => s.resumeCfi)).toEqual(["page:6"])
  })
})
