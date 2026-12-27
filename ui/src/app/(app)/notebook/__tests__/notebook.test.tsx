// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query"
import { cleanup, render, screen } from "@testing-library/react"
import { afterEach, expect, it, vi } from "vitest"

import Notebook from "../page"

vi.mock("next/navigation", () => ({ useRouter: () => ({ push: vi.fn(), replace: vi.fn() }) }))
// TopBar reads the sidebar context, which this test does not stand up.
vi.mock("@/components/TopBar", () => ({ TopBar: () => null }))

afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
})

// The page looked its books up in the first 500 of the library, so in a
// bigger one a note's book could read as deleted.
it("names a note's book from the answer that brought the note", async () => {
  const note = { color: "", createdAt: "2026-12-01T10:00:00Z", updatedAt: "2026-12-01T10:00:00Z" }
  vi.stubGlobal("fetch", (input: string) =>
    Promise.resolve(
      Response.json(
        input.startsWith("/api/v1/annotations")
          ? {
              annotations: [
                { ...note, id: "a1", bookId: "b900", note: "kept" },
                { ...note, id: "a2", bookId: "gone", note: "orphan" },
              ],
              books: [{ id: "b900", title: "The 900th Book", author: "A", format: "EPUB" }],
            }
          : { books: [], total: 900 }
      )
    )
  )
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <Notebook />
    </QueryClientProvider>
  )

  expect((await screen.findAllByText("The 900th Book")).length).toBeGreaterThan(0)
  expect(screen.getAllByText("Book no longer in library")).toHaveLength(1)
})

// A bookmark's label is stored where a highlight keeps its passage, and was
// shown as one.
it("calls a bookmark a bookmark", async () => {
  const at = { bookId: "b1", createdAt: "2026-12-01T10:00:00Z", updatedAt: "2026-12-01T10:00:00Z" }
  vi.stubGlobal("fetch", () =>
    Promise.resolve(
      Response.json({
        annotations: [
          { ...at, id: "a1", color: "bookmark", locator: "page:12", selectedText: "Bookmark · p. 12" },
          { ...at, id: "a2", color: "", selectedText: "a passage" },
          { ...at, id: "a3", color: "", selectedText: "another", note: "why" },
        ],
        books: [],
      })
    )
  )
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <Notebook />
    </QueryClientProvider>
  )

  await screen.findByText("a passage")
  expect(screen.getByText(/^bookmark · /)).toBeTruthy()
  expect(screen.queryByText("Bookmark · p. 12")).toBeNull()
  expect(screen.getAllByText(/^highlight · /)).toHaveLength(2)
})
