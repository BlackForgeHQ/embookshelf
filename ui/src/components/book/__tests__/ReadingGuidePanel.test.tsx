// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query"
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react"
import { afterEach, beforeEach, expect, it, vi } from "vitest"

import { ReadingGuidePanel } from "@/components/book/ReadingGuidePanel"

function reply(status: number, body: unknown) {
  return {
    ok: status < 400,
    status,
    statusText: String(status),
    json: () => Promise.resolve(body),
    text: () => Promise.resolve(JSON.stringify(body)),
  }
}

let markdownReply: unknown = { state: "none", stale: false }
let guideReply: unknown = null
let generating = false
let guideError: string | undefined

beforeEach(() => {
  guideReply = null
  generating = false
  guideError = undefined
  vi.stubGlobal("fetch", (input: RequestInfo | URL, init?: RequestInit) => {
    const url = String(input)
    if (url === "/api/v1/books/b1/guide" && init?.method === "POST") {
      return Promise.resolve(reply(202, null))
    }
    if (url === "/api/v1/books/b1/guide") {
      return Promise.resolve(
        guideReply || generating || guideError
          ? reply(200, { guide: guideReply, generating, error: guideError })
          : reply(404, { error: "not found" })
      )
    }
    if (url === "/api/v1/books/b1/markdown") {
      return Promise.resolve(reply(200, markdownReply))
    }
    if (url === "/api/v1/me") {
      return Promise.resolve(reply(200, { user: { id: "u1", role: "admin" } }))
    }
    return Promise.reject(new Error(`unexpected fetch: ${url}`))
  })
})

afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
})

const sandGuide = {
  about: "Sand.",
  audience: "",
  notFor: "",
  problems: "",
  sourceKind: "full_text",
  model: "m",
  language: "en",
  generatedAt: "2026-01-01T00:00:00Z",
  editedByUser: false,
}

function renderPanel(format: string) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  return render(
    <QueryClientProvider client={client}>
      <ReadingGuidePanel bookId="b1" format={format} />
    </QueryClientProvider>
  )
}

// The loud-failure rule end-to-end (ADR-0033 §5): a conversion that
// failed after the guide was enqueued surfaces its message verbatim in
// the panel, not a permanent "no guide yet".
it("surfaces a failed conversion verbatim for a convertible book", async () => {
  markdownReply = {
    state: "failed",
    stale: false,
    error: "PDF has no extractable text (Scanned, 1 pages): OCR is required",
  }
  renderPanel("PDF")
  await waitFor(() => {
    expect(screen.getByText(/OCR is required/)).toBeTruthy()
  })
})

it("shows converting state while the rendition is in flight", async () => {
  markdownReply = { state: "running", stale: false }
  renderPanel("PDF")
  await waitFor(() => {
    expect(screen.getByText(/Converting the book's text/)).toBeTruthy()
  })
})

it("never queries markdown status for an EPUB", async () => {
  markdownReply = { state: "failed", stale: false, error: "should not appear" }
  renderPanel("EPUB")
  await waitFor(() => {
    expect(screen.getByText(/No reading guide yet/)).toBeTruthy()
  })
  expect(screen.queryByText(/should not appear/)).toBeNull()
})

// The hang this panel shipped with (#350): no refetchInterval on the
// markdown dependency, so "Converting…" could never observe the
// transition it describes. The poll comes from lib/artifactRun now —
// this drives it with fake timers: pending on the first fetch, failed
// on the next, and the panel must move.
it("polls the conversion and surfaces the transition", async () => {
  vi.useFakeTimers()
  try {
    markdownReply = { state: "pending", stale: false }
    renderPanel("PDF")

    await vi.waitFor(() => {
      expect(
        screen.getByText(/Converting the book's text/i)
      ).toBeTruthy()
    })

    markdownReply = {
      state: "failed",
      stale: false,
      error: "scanned PDF: 3 of 3 pages have no text layer",
    }
    // Past one poll tick.
    await vi.advanceTimersByTimeAsync(5000)

    await vi.waitFor(() => {
      expect(
        screen.getByText(/Book text conversion failed: scanned PDF/i)
      ).toBeTruthy()
    })
  } finally {
    vi.useRealTimers()
  }
})

// Generating a guide starts the conversion it reads from, so the click
// has to refresh that status too. Without it the panel went on offering
// Generate while the server converted, and never showed a failure.
it("follows the conversion that Generate starts", async () => {
  markdownReply = { state: "none", stale: false }
  renderPanel("PDF")
  const generate = await screen.findByRole("button", {
    name: /Generate reading guide/,
  })
  // The server has the row pending before it answers the POST.
  markdownReply = { state: "pending", stale: false }
  fireEvent.click(generate)
  await waitFor(() => {
    expect(screen.getByText(/Converting the book's text/)).toBeTruthy()
  })
})

// Regenerate converts again too, and a guide already on screen must not
// hide that the conversion failed: the old text would look like the new.
it("says beside Regenerate that the conversion failed", async () => {
  guideReply = sandGuide
  markdownReply = { state: "failed", stale: false, error: "OCR is required" }
  renderPanel("PDF")
  await waitFor(() => {
    expect(screen.getByRole("button", { name: "Regenerate" })).toBeTruthy()
    expect(
      screen.getByText("Book text conversion failed: OCR is required")
    ).toBeTruthy()
  })
  expect(screen.getByText("Sand.")).toBeTruthy()
})

// The gap between the conversion and the guide: the panel went back to
// offering Generate, and a second click could pay for a second guide.
it("waits for a guide that is on its way, and shows why a try failed", async () => {
  vi.useFakeTimers()
  try {
    markdownReply = { state: "ready", stale: false }
    generating = true
    renderPanel("PDF")
    await vi.waitFor(() => {
      expect(screen.getByText(/Writing the reading guide/)).toBeTruthy()
    })
    expect(screen.queryByRole("button")).toBeNull()

    generating = false
    guideError = "llm: 401 Unauthorized"
    await vi.advanceTimersByTimeAsync(5000)
    await vi.waitFor(() => {
      expect(
        screen.getByText("The last try failed: llm: 401 Unauthorized")
      ).toBeTruthy()
      expect(
        screen.getByRole("button", { name: /Generate reading guide/ })
      ).toBeTruthy()
    })
  } finally {
    vi.useRealTimers()
  }
})

it("does not offer to regenerate a guide already being rewritten", async () => {
  guideReply = sandGuide
  generating = true
  renderPanel("EPUB")
  const button = await screen.findByRole("button", {
    name: /Writing a new guide/,
  })
  expect((button as HTMLButtonElement).disabled).toBe(true)
  expect(screen.getByText("Sand.")).toBeTruthy()
})
