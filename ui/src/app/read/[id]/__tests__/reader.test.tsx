// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query"
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"

import Reader from "@/app/read/[id]/page"

// The four shells against their real renderers: what they show while a
// book opens, and when it does not. The session's own rules are
// useReadingSession's test; this is that every shell is wired to it.

vi.mock("@/hooks/useRoute", () => ({ useRouteId: () => "b1" }))
const router = { push: vi.fn(), replace: vi.fn() }
vi.mock("next/navigation", () => ({ useRouter: () => router }))

const pdf = vi.hoisted(() => ({ pages: 240, corrupt: false }))
vi.mock("@/lib/pdfjs", () => ({
  loadPdfjs: async () => ({
    getDocument: () => ({
      promise: pdf.corrupt
        ? Promise.reject(new Error("Invalid PDF structure"))
        : Promise.resolve({
            numPages: pdf.pages,
            loadingTask: { destroy: () => undefined },
            // Never resolves: jsdom has no canvas to draw a page on.
            getPage: () => new Promise(() => {}),
          }),
      destroy: () => undefined,
    }),
  }),
}))
// How often a book was laid out, and whether laying it out ever finishes.
const epub = vi.hoisted(() => ({ boots: 0, slow: false }))
vi.mock("epubjs", () => ({
  default: () => ({
    ready: epub.slow
      ? new Promise(() => {})
      : Promise.reject(new Error("not a zip")),
    renderTo: () => (epub.boots++, {
      themes: { default: () => undefined },
      on: () => undefined,
      destroy: () => undefined,
    }),
    destroy: () => undefined,
  }),
}))

const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), {
    status,
    headers: { "content-type": "application/json" },
  })

/** Opens a book. `pages` is the comic page count, or null to refuse it. */
function open(
  over: Record<string, unknown>,
  pages: number | null = 10,
  client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
) {
  const book = {
    id: "b1",
    title: "T",
    author: "A",
    progress: 0,
    genres: [],
    moods: [],
    tags: [],
    hasCover: false,
    ...over,
  }
  vi.stubGlobal("fetch", (input: RequestInfo | URL) => {
    const url = String(input)
    if (url.endsWith("/books/b1"))
      return Promise.resolve(gone ? json({ error: "down" }, 503) : json({ book }))
    if (url.endsWith("/pages"))
      return Promise.resolve(
        pages === null ? json({ error: "bad archive" }, 500) : json({ count: pages })
      )
    if (url.includes("/annotations"))
      return Promise.resolve(json({ annotations: [] }))
    if (url.endsWith("/progress"))
      return Promise.resolve(new Response(null, { status: 204 }))
    return Promise.resolve(json({ error: "not found" }, 404))
  })
  return render(
    <QueryClientProvider client={client}>
      <Reader />
    </QueryClientProvider>
  )
}

/** The filled fraction of the one progress bar on screen. */
const filled = () =>
  Number(
    /scaleX\((.*)\)/.exec(
      document.querySelector<HTMLElement>('[style*="scaleX"]')?.style
        .transform ?? ""
    )?.[1]
  )

// The server has stopped answering for the book.
let gone = false

beforeEach(() => {
  gone = false
  epub.boots = 0
  epub.slow = false
  pdf.pages = 240
  pdf.corrupt = false
  Element.prototype.scrollIntoView = () => undefined
})
afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
})

describe("a book left part-way", () => {
  it("opens a PDF with its progress, before anything is scrolled", async () => {
    open({ format: "PDF", progress: 0.5, resumeCfi: "page:120" })
    await screen.findByText("A · p.120 / p.240")
    expect(filled()).toBeCloseTo(119 / 239, 4)
  })

  it("shows a comic's saved progress while its pages are counted", async () => {
    open({ format: "CBZ", progress: 0.25, resumeCfi: "page:3" })
    await screen.findByText("Loading comic…")
    expect(filled()).toBe(0.25)
    await screen.findByAltText("Page 3")
    // The page is on screen a render before the reader reports it.
    await waitFor(() => expect(filled()).toBeCloseTo(2 / 9, 4))
  })

  // Progress is the book's, shared by both Renditions; the clock is not.
  it("starts an unheard recording at its beginning", async () => {
    open({ format: "MP3", progress: 0.8, durationSeconds: 600 })
    await screen.findByLabelText("Play")
    expect(filled()).toBe(0)
  })
})

describe("the book reloading", () => {
  const cache = (over: Record<string, unknown>) => {
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
    client.setQueryData(["book", "b1"], {
      id: "b1", title: "T", author: "A", progress: 0, genres: [], moods: [], tags: [], hasCover: false, ...over,
    })
    return client
  }

  // Read on the phone since this tab last asked. Opening at the old place
  // would write it over the new one with the first page turned.
  it("opens where the server says, not where the cache does", async () => {
    open({ format: "CBZ", progress: 0.6, resumeCfi: "page:7" }, 10,
      cache({ format: "CBZ", progress: 0.2, resumeCfi: "page:3" }))
    await screen.findByAltText("Page 7")
    expect(screen.queryByAltText("Page 3")).toBeNull()
  })

  it("opens at the cached place when the server does not answer", async () => {
    gone = true
    open({}, 10, cache({ format: "CBZ", progress: 0.2, resumeCfi: "page:3" }))
    await screen.findByAltText("Page 3")
  })

  it("does not lay the book out again while it is being read", async () => {
    epub.slow = true
    const client = cache({ format: "EPUB" })
    open({ format: "EPUB", resumeCfi: "epubcfi(/6/2)" }, 10, client)
    await waitFor(() => expect(epub.boots).toBe(1))
    client.setQueryData(["book", "b1"], (b: object) => ({ ...b, resumeCfi: "epubcfi(/6/8)" }))
    await new Promise((r) => setTimeout(r, 50))
    expect(epub.boots).toBe(1)
  })

  it("keeps the book open when a reload fails", async () => {
    const client = cache({ format: "CBZ" })
    open({ format: "CBZ", resumeCfi: "page:3" }, 10, client)
    await screen.findByAltText("Page 3")
    gone = true
    await client.invalidateQueries({ queryKey: ["book", "b1"] })
    await waitFor(() => expect(client.getQueryState(["book", "b1"])?.status).toBe("error"))
    expect(screen.getByAltText("Page 3")).toBeTruthy()
    expect(screen.queryByText("Book not found.")).toBeNull()
  })
})

it("counts a one-page PDF as read, as it does a one-page comic", async () => {
  pdf.pages = 1
  open({ format: "PDF" })
  await screen.findByText("A · p.1 / p.1")
  expect(filled()).toBe(1)
})

describe("a book that will not open", () => {
  const refused = async () =>
    expect((await screen.findByRole("alert")).textContent).toBe(
      "Couldn't open this book."
    )

  it("says so for an EPUB", async () => {
    open({ format: "EPUB" })
    await refused()
  })

  it("says so for a PDF, and stops saying it is loading", async () => {
    pdf.corrupt = true
    open({ format: "PDF", progress: 0.5, resumeCfi: "page:120" })
    await refused()
    expect(screen.queryByText("Loading PDF…")).toBeNull()
    expect(filled()).toBe(0.5)
  })

  it("says so for a comic, without a full bar", async () => {
    open({ format: "CBZ", progress: 0.1, resumeCfi: "page:3" }, null)
    await refused()
    expect(screen.queryByText("Loading comic…")).toBeNull()
    expect(filled()).toBe(0.1)
  })

  it("says so for a recording", async () => {
    const { container } = open({ format: "MP3" })
    await screen.findByLabelText("Play")
    fireEvent.error(container.querySelector("audio")!)
    await refused()
  })
})

it("keeps a comic open when one page image fails to load", async () => {
  open({ format: "CBZ" })
  fireEvent.error(await screen.findByAltText("Page 1"))
  expect(screen.queryByRole("alert")).toBeNull()
  expect(screen.getByAltText("Page 1")).not.toBeNull()
})

// The browser's prompt is gone once it is answered, and so was the note.
it("offers a note that would not save again", async () => {
  open({ format: "PDF", progress: 0.5, resumeCfi: "page:120" })
  const prompt = vi.fn<(m: string, was?: string) => string | null>(() => "worth keeping")
  vi.stubGlobal("prompt", prompt)
  const answer = globalThis.fetch
  vi.stubGlobal("fetch", (url: string, init?: RequestInit) =>
    init?.method === "POST" && url.endsWith("/annotations")
      ? Promise.resolve(json({ error: "down" }, 503))
      : answer(url, init)
  )
  await screen.findByText("A · p.120 / p.240")
  fireEvent.click(screen.getByLabelText("Notes"))
  const add = await screen.findByRole<HTMLButtonElement>("button", { name: /New note on page/ })
  const offered = async () => {
    await waitFor(() => expect(add.disabled).toBe(false))
    fireEvent.click(add)
    return prompt.mock.lastCall?.[1]
  }

  expect(await offered()).toBeUndefined()
  await waitFor(async () => expect(await offered()).toBe("worth keeping"))
})
