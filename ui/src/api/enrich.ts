import { api } from "./client"
import { bookQueryKey } from "./books"
import { bookChanged } from "./facts"
import { defineMutation } from "./mutation"
import { defineQuery } from "./query"
import type { BookDetail } from "./books"

// Mirrors internal/handler/enrich.go enrichMatchDTO.
export type EnrichMatch = {
  source: "google_books" | "open_library" | string
  sourceId: string
  title: string
  authors: Array<string>
  description?: string
  publisher?: string
  year?: number
  isbn?: string
  series?: string
  categories?: Array<string>
  language?: string
  coverUrl?: string
  confidence: number
}

// Wire-side provider IDs (matches internal/provider/provider.go Source
// constants) mapped to display labels. Used for the enrichment panel's
// empty-state copy so the UI lists what was actually searched.
export const PROVIDER_LABELS: Record<string, string> = {
  google_books: "Google Books",
  open_library: "Open Library",
  hardcover: "Hardcover",
  goodreads: "Goodreads",
  amazon: "Amazon",
  duckduckgo: "DuckDuckGo",
}

// Every field goes over the wire, the empty ones too: a field the user has
// cleared is not searched by, while one left out would be the book's own.
export type EnrichQuery = { title: string; author: string; isbn: string }

export const applyCoverFromUrl = defineMutation({
  fn: (args: { bookId: string; url: string }): Promise<{ coverMime: string }> =>
    api<{ coverMime: string }>(`/api/v1/books/${args.bookId}/cover-from-url`, {
      method: "POST",
      body: JSON.stringify({ url: args.url }),
    }),
  invalidates: (args) => bookChanged(args.bookId),
})

export const removeCover = defineMutation({
  fn: (bookId: string): Promise<void> =>
    api<void>(`/api/v1/books/${bookId}/cover`, { method: "DELETE" }),
  invalidates: (bookId) => bookChanged(bookId),
})

// StreamEvent frames sent by the SSE-based fetch endpoint. The `done`
// frame is the terminator — callers should close the EventSource after
// receiving it so the connection gets released.
export type EnrichStreamEvent =
  | { type: "match"; match: EnrichMatch }
  | { type: "provider-error"; provider: string; error: string }
  | { type: "done"; providers: Array<string> }

// streamEnrichment opens an SSE connection to the streaming fetch
// endpoint and invokes `onEvent` for each frame. Returns a cancel
// function that aborts the underlying EventSource. The browser carries
// session cookies on same-origin EventSource requests automatically.
export function streamEnrichment(
  bookId: string,
  q: EnrichQuery,
  onEvent: (ev: EnrichStreamEvent) => void
): () => void {
  const es = new EventSource(
    `/api/v1/books/${bookId}/enrich/stream?${new URLSearchParams(q)}`,
    { withCredentials: true }
  )
  es.addEventListener("match", (e) => {
    try {
      const match = JSON.parse(e.data) as EnrichMatch
      onEvent({ type: "match", match })
    } catch {
      /* ignore malformed frame */
    }
  })
  es.addEventListener("provider-error", (e) => {
    try {
      const data = JSON.parse(e.data) as {
        provider: string
        error: string
      }
      onEvent({ type: "provider-error", ...data })
    } catch {
      /* ignore */
    }
  })
  es.addEventListener("done", (e) => {
    try {
      const data = JSON.parse(e.data) as {
        providers: Array<string>
      }
      onEvent({ type: "done", providers: data.providers })
    } catch {
      onEvent({ type: "done", providers: [] })
    }
    es.close()
  })
  es.onerror = () => {
    // Browsers reconnect automatically on transient errors; bail out
    // cleanly when the server has closed the stream or auth fails.
    if (es.readyState === EventSource.CLOSED) {
      onEvent({ type: "done", providers: [] })
    }
  }
  return () => es.close()
}

// ApplyMatchBody mirrors internal/handler/enrich.go applyMetadataReq.
// A field that is left out stays as it is; the server consults per-field
// locks before writing the others.
export type ApplyMatchBody = Partial<Omit<EnrichMatch, "confidence">> & {
  mergeCategories?: boolean
  applyCover?: boolean
}

// Mirrors service.MatchChange, one field in which a match differs from the
// book, and matchFields, the names it goes by.
export type MatchChange = {
  field:
    | "title"
    | "author"
    | "description"
    | "publisher"
    | "year"
    | "isbn"
    | "isbn10"
    | "series"
    | "language"
    | "categories"
    | "cover"
  current: string
  next: string
  /** Applying the match leaves this field as it is. */
  locked: boolean
}

/** What applying the whole match would change. */
export const matchPreviewQuery = (bookId: string, match: EnrichMatch) =>
  defineQuery<Array<MatchChange>>({
    // Under the book's key, because it changes with the book: a lock set in
    // another tab has to show here.
    key: [...bookQueryKey(bookId), "match-preview", match],
    fn: async () => {
      const { changes } = await api<{ changes: Array<MatchChange> }>(
        `/api/v1/books/${bookId}/metadata/preview`,
        {
          method: "POST",
          body: JSON.stringify({ ...match, applyCover: true }),
        }
      )
      return changes
    },
  })

export const applyEnrichmentMatch = defineMutation({
  fn: async (args: {
    bookId: string
    body: ApplyMatchBody
  }): Promise<BookDetail> => {
    const { book } = await api<{ book: BookDetail }>(
      `/api/v1/books/${args.bookId}/metadata`,
      {
        method: "PUT",
        body: JSON.stringify(args.body),
      }
    )
    return book
  },
  invalidates: (args) => bookChanged(args.bookId),
})

export type ISBNLookupResult = { provider: string; match: EnrichMatch }

export async function lookupByISBN(isbn: string): Promise<ISBNLookupResult> {
  return api<ISBNLookupResult>("/api/v1/books/metadata/isbn-lookup", {
    method: "POST",
    body: JSON.stringify({ isbn }),
  })
}
