// @vitest-environment jsdom
import type { ReactNode } from "react"
import { QueryClient, QueryClientProvider } from "@tanstack/react-query"
import { act, renderHook } from "@testing-library/react"
import { afterEach, beforeEach, expect, it, vi } from "vitest"

import type { ApiMutation } from "../mutation"
import {
  audiobookEstimateQuery,
  audiobookVoicesQuery,
  bookAudiobookQuery,
  deleteAudiobook,
  saveAudiobookSettings,
} from "../audiobooks"
import { recentAnnotationsQuery } from "../annotations"
import { approveBookDrop, bookdropQuery } from "../bookdrop"
import {
  addBookToShelf,
  bookQuery,
  booksQuery,
  createShelf,
  deleteBook,
  deleteShelf,
  librariesQuery,
  patchBook,
  publishShelf,
  shelvesQuery,
  updateShelf,
} from "../books"
import { converterCoverageQuery, updateConverterSettings } from "../converter"
import { applyCoverFromUrl, applyEnrichmentMatch, removeCover } from "../enrich"
import { bookEpubQuery } from "../epub"
import { bookGuideQuery, guideEstimateQuery, saveReadingGuideSettings } from "../guides"
import { useApiMutation } from "../mutation"
import { readingStatsQuery } from "../reading"
import { searchQuery } from "../search"
import {
  createLibrary,
  deleteLibrary,
  instanceInfoQuery,
  instanceSummaryQuery,
  settingsLibrariesQuery,
  settingsUsersQuery,
} from "../settings"
import { statsQuery } from "../stats"

// Everything a page may have on screen, by a name to complain with.
const reads = {
  book: bookQuery("b1"),
  "another book": bookQuery("b2"),
  list: booksQuery({ library: "main" }),
  "shelf list": booksQuery({ shelf: "to-read" }),
  shelves: shelvesQuery,
  libraries: librariesQuery,
  "admin libraries": settingsLibrariesQuery,
  stats: statsQuery,
  "reading stats": readingStatsQuery(84),
  search: searchQuery("dune"),
  summary: instanceSummaryQuery,
  "instance panel": instanceInfoQuery,
  notes: recentAnnotationsQuery(),
  coverage: converterCoverageQuery,
  "guide estimate": guideEstimateQuery,
  bookdrop: bookdropQuery,
  narration: bookAudiobookQuery("b1"),
  "narration estimate": audiobookEstimateQuery("b1"),
  voices: audiobookVoicesQuery,
  guide: bookGuideQuery("b1"),
  epub: bookEpubQuery("b1"),
  users: settingsUsersQuery,
}
type Read = keyof typeof reads

const BOOK: Array<Read> = ["book", "list", "shelf list", "shelves", "stats", "reading stats", "search", "notes"]
const COLLECTION: Array<Read> = [
  "list", "shelf list", "shelves", "libraries", "admin libraries", "stats",
  "reading stats", "search", "summary", "instance panel", "notes", "coverage", "guide estimate",
]
const SHELVES: Array<Read> = [
  "book", "another book", "list", "shelf list", "shelves", "stats", "reading stats", "search",
]

let client: QueryClient
beforeEach(() => {
  client = new QueryClient()
  for (const read of Object.values(reads)) client.setQueryData(read.key, {})
  vi.stubGlobal("fetch", () =>
    Promise.resolve(
      new Response("{}", { headers: { "Content-Type": "application/json" } })
    )
  )
})
afterEach(() => vi.unstubAllGlobals())

// The bug this pins: whoever wrote a mutation had to remember every read
// that depends on it, and the smart shelves' counts, the shelf's own list and
// a deleted library's books were forgotten.
// eslint-disable-next-line @typescript-eslint/no-explicit-any
const changes: Array<[string, ApiMutation<any, any>, unknown, Array<Read>]> = [
  ["an edited book", patchBook, { id: "b1", patch: {} }, BOOK],
  ["an applied match", applyEnrichmentMatch, { bookId: "b1", body: {} }, BOOK],
  ["a new cover", applyCoverFromUrl, { bookId: "b1", url: "u" }, BOOK],
  ["a removed cover", removeCover, "b1", BOOK],
  ["a deleted book", deleteBook, "b1", ["book", ...COLLECTION]],
  ["an approved import", approveBookDrop, { id: "i1" }, ["bookdrop", ...COLLECTION]],
  ["a new library", createLibrary, { name: "n", kind: "local" }, COLLECTION],
  ["a deleted library", deleteLibrary, { id: "l1" }, COLLECTION],
  ["a new shelf", createShelf, { name: "n" }, SHELVES],
  ["a changed shelf", updateShelf, { slug: "to-read", body: {} }, SHELVES],
  ["a published shelf", publishShelf, { slug: "to-read", isPublic: true }, SHELVES],
  ["a deleted shelf", deleteShelf, "to-read", SHELVES],
  ["a shelved book", addBookToShelf, { bookId: "b1", shelfSlug: "to-read" }, SHELVES],
  ["a deleted narration", deleteAudiobook, "b1", ["narration", "book"]],
  ["another speech engine", saveAudiobookSettings, {}, ["voices", "narration estimate"]],
  ["another guide model", saveReadingGuideSettings, {}, ["guide estimate"]],
  ["another converter", updateConverterSettings, {}, ["coverage", "guide estimate"]],
]

it.each(changes)("%s reloads what shows it, and nothing else", async (_, mutation, vars, stale) => {
  const { result } = renderHook(() => useApiMutation(mutation), {
    wrapper: ({ children }: { children: ReactNode }) => (
      <QueryClientProvider client={client}>{children}</QueryClientProvider>
    ),
  })
  await act(() => result.current.mutateAsync(vars))

  const reloaded = (Object.keys(reads) as Array<Read>).filter(
    (name) => client.getQueryState(reads[name].key)?.isInvalidated
  )
  expect(reloaded.sort()).toEqual([...stale].sort())
})
