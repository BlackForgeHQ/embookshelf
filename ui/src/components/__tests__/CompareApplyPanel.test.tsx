// @vitest-environment jsdom
// ui/src/components/__tests__/CompareApplyPanel.test.tsx
import { QueryClient, QueryClientProvider } from "@tanstack/react-query"
import {
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
} from "@testing-library/react"
import { afterEach, beforeEach, expect, it, vi } from "vitest"

import { CompareApplyPanel, buildApplyBody } from "../metadata/CompareApplyPanel"
import type { BookDetail } from "@/api/books"
import type { EnrichMatch, MatchChange } from "@/api/enrich"
import { bookQueryKey } from "@/api/books"

const book = { id: "b1", title: "Old Title", hasCover: false } as BookDetail

const match: EnrichMatch = {
  source: "google_books",
  sourceId: "g1",
  title: "New Title",
  authors: ["New Author"],
  description: "new desc",
  year: 2024,
  isbn: "0306406152",
  coverUrl: "https://example.com/cover.jpg",
  confidence: 92,
}

// What the server answers. The year's lock is called publishDate and a short
// ISBN has a field of its own: two things the panel used to get wrong, and
// now has no say in.
let changes: Array<MatchChange>
let applied: Array<unknown>
let queryClient: QueryClient

beforeEach(() => {
  changes = [
    { field: "title", current: "Old Title", next: "New Title", locked: false },
    { field: "year", current: "1999", next: "2024", locked: true },
    { field: "isbn10", current: "", next: "0306406152", locked: false },
  ]
  applied = []
  vi.stubGlobal("fetch", (url: string, init?: RequestInit) => {
    if (url.endsWith("/metadata/preview"))
      return Promise.resolve(new Response(JSON.stringify({ changes })))
    applied.push(JSON.parse(String(init?.body)))
    return Promise.resolve(new Response(JSON.stringify({ book })))
  })
  queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } })
})
afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
})

const open = () =>
  render(
    <QueryClientProvider client={queryClient}>
      <CompareApplyPanel
        book={book}
        match={match}
        onClose={vi.fn()}
        onApplied={vi.fn()}
      />
    </QueryClientProvider>
  )

const box = (label: string) =>
  screen.getByRole<HTMLButtonElement>("checkbox", { name: `Apply ${label}` })

it("shows the server's answer and applies what is ticked of it", async () => {
  open()
  await screen.findByText("New Title")
  expect(screen.getAllByRole("checkbox")).toHaveLength(3)
  expect(box("Year").disabled).toBe(true)
  expect(box("Year").getAttribute("aria-checked")).toBe("false")

  fireEvent.click(box("Title"))
  fireEvent.click(screen.getByRole("button", { name: "Apply selected" }))
  await waitFor(() => expect(applied).toHaveLength(1))
  expect(applied[0]).toEqual({
    source: "google_books",
    sourceId: "g1",
    isbn: "0306406152",
    applyCover: false,
  })
})

it("follows the book, and keeps what was unticked", async () => {
  open()
  await screen.findByText("New Title")
  fireEvent.click(box("Title"))

  changes = changes.map((c) => ({ ...c, locked: c.field === "isbn10" }))
  await queryClient.invalidateQueries({ queryKey: bookQueryKey("b1") })
  await waitFor(() => expect(box("ISBN-10").disabled).toBe(true))
  expect(box("Year").getAttribute("aria-checked")).toBe("true")
  expect(box("Title").getAttribute("aria-checked")).toBe("false")
})

it("says so when there is nothing to change", async () => {
  changes = []
  open()
  await screen.findByText(/already says everything/)
  const apply = screen.getByRole<HTMLButtonElement>("button", {
    name: "Apply selected",
  })
  expect(apply.disabled).toBe(true)
})

it("sends the cover's address only with the cover", () => {
  expect(buildApplyBody(match, ["cover", "author"])).toEqual({
    source: "google_books",
    sourceId: "g1",
    authors: ["New Author"],
    coverUrl: "https://example.com/cover.jpg",
    applyCover: true,
  })
  expect(buildApplyBody(match, ["title"]).coverUrl).toBeUndefined()
})
