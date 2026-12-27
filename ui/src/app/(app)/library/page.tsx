"use client"

import { useState } from "react"

import type { Book } from "@/api/books"
import { booksQuery, librariesQuery, shelvesQuery } from "@/api/books"
import { useApiQuery } from "@/api/query"
import { Cover, StarRating } from "@/components/Cover"
import { Icon } from "@/components/Icon"
import { ProgressBar } from "@/components/ProgressBar"
import { NotebookEmpty } from "@/components/SettingsShared"
import { ShelfIcon } from "@/components/ShelfIcon"
import { TopBar } from "@/components/TopBar"
import { Button } from "@/components/ui/button"
import { Skeleton } from "@/components/ui/skeleton"
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select"
import { volumes } from "@/lib/format"
import { BOOK_FORMATS } from "@/lib/formats"
import type { LibraryView } from "@/lib/libraryView"
import { LIBRARY_WINDOW, libraryView } from "@/lib/libraryView"
import type { LibraryLayout, LibrarySearch, LibrarySort } from "@/lib/routes"
import { parseLibrarySearch, paths } from "@/lib/routes"
import { useRouteSearch } from "@/hooks/useRoute"
import { useAppRouter } from "@/lib/navigation"

type Layout = LibraryLayout
type SortKey = LibrarySort

export default function LibraryPage() {
  const router = useAppRouter()
  const search = useRouteSearch(parseLibrarySearch)
  const layout: Layout = search.layout ?? "grid"
  const sortBy: SortKey = search.sort ?? "title"

  const libraries = useApiQuery(librariesQuery)
  const shelves = useApiQuery(shelvesQuery)
  const view = libraryView(search, shelves.data, libraries.data)

  // How much of the view has been asked for. Named by the request it was
  // grown for, so another view starts from the top again.
  // ponytail: one growing request, which sends the rows on screen again.
  // Page by offset if a library of tens of thousands makes that slow.
  const requestKey = JSON.stringify(view.request)
  const [grown, setGrown] = useState({ requestKey, limit: LIBRARY_WINDOW })
  const limit =
    grown.requestKey === requestKey ? grown.limit : LIBRARY_WINDOW

  const books = useApiQuery(booksQuery({ ...view.request, limit }), {
    // Hold the previous grid while a filter changes rather than blanking
    // the page — the key carries the filter, so this is a different query.
    placeholderData: (prev) => prev,
  })

  const rows = books.data?.books ?? []
  const total = books.data?.total ?? 0

  const show = (change: LibrarySearch) => {
    router.push(paths.library({ ...search, ...change }))
  }

  const openBook = (id: string) => router.push(paths.book(id))

  const layoutBtn = (name: Layout, label: string) => (
    <Button
      variant={layout === name ? "default" : "ghost"}
      className={layout === name ? "shadow-sm" : ""}
      size="icon-sm"
      onClick={() => show({ layout: name })}
      title={label}
      aria-label={`${label} layout`}
      aria-pressed={layout === name}
    >
      <Icon
        name={name === "shelf" ? "shelf" : name === "grid" ? "grid" : "list"}
        size={13}
      />
    </Button>
  )

  return (
    <div className="fade-in">
      <TopBar
        title={
          view.icon ? (
            <span className="inline-flex items-center gap-2">
              <ShelfIcon name={view.icon} size={22} />
              <span>{view.title}</span>
            </span>
          ) : (
            view.title
          )
        }
        subtitle={view.subtitle}
        right={
          <div className="flex items-center gap-1 rounded-md border border-border bg-muted p-1">
            {layoutBtn("shelf", "Shelf")}
            {layoutBtn("grid", "Grid")}
            {layoutBtn("list", "List")}
          </div>
        }
      />

      {/* Filter rail */}
      <div className="flex flex-wrap items-center gap-3 border-b border-border bg-muted/50 px-4 py-3 md:px-8">
        <span className="text-xs font-semibold tracking-wider text-muted-foreground uppercase">
          Filter
        </span>
        {[undefined, ...BOOK_FORMATS].map((f) => (
          <button
            key={f ?? "all"}
            aria-pressed={search.format === f}
            className={`cursor-pointer rounded-full px-3 py-1.5 text-xs font-medium transition-colors ${search.format === f ? "bg-primary text-primary-foreground" : "bg-transparent text-muted-foreground hover:bg-muted"}`}
            onClick={() => show({ format: f })}
            style={{ border: "none" }}
          >
            {f ?? "All formats"}
          </button>
        ))}
        <div className="grow" />
        <span className="text-xs font-semibold tracking-wider text-muted-foreground uppercase">
          Sort
        </span>
        <Select
          value={sortBy}
          onValueChange={(v) =>
            // Drop the param when the user picks the default — keeps URLs clean.
            show({ sort: v === "title" ? undefined : (v as SortKey) })
          }
        >
          <SelectTrigger size="sm" className="w-auto">
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            <SelectItem value="added">Recently added</SelectItem>
            <SelectItem value="title">Title</SelectItem>
            <SelectItem value="author">Author</SelectItem>
            <SelectItem value="rating">Rating</SelectItem>
          </SelectContent>
        </Select>
        <span
          className="mono"
          style={{ fontSize: 11, color: "var(--color-ink-3)", marginLeft: 8 }}
        >
          {books.isLoading
            ? "loading…"
            : rows.length < total
              ? `${rows.length.toLocaleString()} of ${volumes(total)}`
              : volumes(total)}
        </span>
      </div>

      {/* Content. Keyed on the loading flag so the skeleton→covers swap
          crossfades (120ms, opacity only) instead of popping in one
          frame — the skeleton's grid geometry already matches, so
          nothing shifts. */}
      <div className="flex-1 p-4 pb-20 md:p-8">
        <div key={books.isLoading ? "skeleton" : "content"} className="fade-in">
          {books.isError ? (
            <ErrorPanel message="Failed to load books." />
          ) : books.isLoading ? (
            <LoadingGrid />
          ) : rows.length === 0 ? (
            <EmptyPanel empty={view.empty} />
          ) : layout === "shelf" ? (
            <ShelfLayout books={rows} onOpen={openBook} />
          ) : layout === "grid" ? (
            <GridLayout books={rows} onOpen={openBook} />
          ) : (
            <ListLayout books={rows} onOpen={openBook} />
          )}
        </div>
        {rows.length < total && (
          <div className="mt-8 flex justify-center">
            <Button
              variant="outline"
              disabled={books.isPlaceholderData}
              onClick={() =>
                setGrown({ requestKey, limit: limit + LIBRARY_WINDOW })
              }
            >
              {books.isPlaceholderData ? "Loading…" : "Show more"}
            </Button>
          </div>
        )}
      </div>
    </div>
  )
}

function ShelfLayout({
  books,
  onOpen,
}: {
  books: Array<Book>
  onOpen: (id: string) => void
}) {
  const chunks: Array<Array<Book>> = []
  const perRow = 8
  for (let i = 0; i < books.length; i += perRow)
    chunks.push(books.slice(i, i + perRow))
  return (
    <div className="flex flex-col gap-10">
      {chunks.map((row, ri) => (
        // eslint-disable-next-line react/no-array-index-key -- rows are fixed-size chunks of the book list — the chunk index is the row
        <div key={ri} className="shelf-row">
          <div className="relative w-full max-w-full overflow-hidden">
            <div className="flex snap-x gap-4 overflow-x-auto pb-4">
              {row.map((b) => (
                <Cover
                  key={b.id}
                  book={b}
                  size="md"
                  onClick={() => onOpen(b.id)}
                />
              ))}
            </div>
          </div>
          <div className="shelf-plank" />
        </div>
      ))}
    </div>
  )
}

function GridLayout({
  books,
  onOpen,
}: {
  books: Array<Book>
  onOpen: (id: string) => void
}) {
  return (
    <div className="grid grid-cols-[repeat(auto-fill,minmax(110px,1fr))] gap-x-6 gap-y-8 md:grid-cols-[repeat(auto-fill,minmax(110px,1fr))]">
      {books.map((b) => (
        <BookCard key={b.id} book={b} onOpen={onOpen} layout="grid" />
      ))}
    </div>
  )
}

function ListLayout({
  books,
  onOpen,
}: {
  books: Array<Book>
  onOpen: (id: string) => void
}) {
  return (
    <div className="overflow-hidden rounded-lg border border-border bg-card shadow-sm">
      <div className="grid grid-cols-[46px_2fr_1.2fr_80px_80px_60px] items-center gap-4 border-b border-border bg-muted/50 px-4 py-2.5 text-sm">
        <span />
        <span className="text-xs font-semibold tracking-wider text-muted-foreground uppercase">
          Title
        </span>
        <span className="text-xs font-semibold tracking-wider text-muted-foreground uppercase">
          Author
        </span>
        <span className="text-xs font-semibold tracking-wider text-muted-foreground uppercase">
          Format
        </span>
        <span className="text-xs font-semibold tracking-wider text-muted-foreground uppercase">
          Rating
        </span>
        <span className="text-xs font-semibold tracking-wider text-muted-foreground uppercase">
          Year
        </span>
      </div>
      {books.map((b) => (
        <BookCard key={b.id} book={b} onOpen={onOpen} layout="list" />
      ))}
    </div>
  )
}

function BookCard({
  book,
  onOpen,
  layout,
}: {
  book: Book
  onOpen: (id: string) => void
  layout: "grid" | "list"
}) {
  if (layout === "list") {
    return (
      <button
        type="button"
        onClick={() => onOpen(book.id)}
        className="group grid w-full grid-cols-[46px_2fr_1.2fr_80px_80px_60px] items-center gap-4 border-b border-border px-4 py-3 text-left transition-colors last:border-0 hover:bg-muted/30"
        aria-label={`Open ${book.title}`}
      >
        <Cover book={book} size="xs" />
        <div>
          <div style={{ fontWeight: 500, fontSize: 14 }}>{book.title}</div>
          {book.series && (
            <div className="text-sm text-muted-foreground italic">
              {book.series}
              {book.seriesNum ? ` #${book.seriesNum}` : ""}
            </div>
          )}
        </div>
        <div style={{ fontSize: 13, color: "var(--color-ink-2)" }}>
          {book.author}
        </div>
        <div
          className="mono"
          style={{ fontSize: 11, color: "var(--color-ink-3)" }}
        >
          {book.format}
        </div>
        <StarRating rating={book.rating} size={11} />
        <div
          className="mono"
          style={{ fontSize: 11, color: "var(--color-ink-3)" }}
        >
          {book.year}
        </div>
      </button>
    )
  }
  return (
    <button
      type="button"
      onClick={() => onOpen(book.id)}
      className="group mx-auto flex w-full max-w-[150px] flex-col gap-3 text-left transition-transform duration-200 hover:scale-[1.02]"
      aria-label={`Open ${book.title}`}
    >
      {/* Fluid override: the grid cell runs 110-150px, and the class's
          fixed 130px cover overflowed the narrow cells. */}
      <Cover
        book={book}
        size="md"
        style={{ width: "100%", height: "auto", aspectRatio: "2 / 3" }}
      />
      <div>
        <div className="mt-1 text-[13px] leading-snug font-medium text-balance transition-colors group-hover:text-primary">
          {book.title}
        </div>
        <div className="mt-0.5 text-xs text-muted-foreground italic">
          {book.author}
        </div>
        {book.progress > 0 && book.progress < 1 && (
          <ProgressBar
            value={book.progress}
            label={`Progress through ${book.title}`}
            style={{ marginTop: 6, height: 2 }}
          />
        )}
      </div>
    </button>
  )
}

// Cover-shaped placeholders in the same grid as GridLayout, so the page
// doesn't render a blank content area while the query is in flight and
// doesn't jump when covers arrive.
function LoadingGrid() {
  return (
    <div
      aria-hidden
      className="grid grid-cols-[repeat(auto-fill,minmax(110px,1fr))] gap-x-6 gap-y-8"
    >
      {Array.from({ length: 12 }, (_, i) => (
        <div key={i} className="flex flex-col gap-2">
          <Skeleton className="aspect-2/3 w-full rounded-[2px]" />
          <Skeleton className="h-3 w-4/5 rounded-[2px]" />
          <Skeleton className="h-3 w-3/5 rounded-[2px]" />
        </div>
      ))}
    </div>
  )
}

function EmptyPanel({ empty }: { empty: LibraryView["empty"] }) {
  return (
    <NotebookEmpty
      title={empty.title}
      body={
        empty.body ?? (
          <>
            Drop an EPUB into <span className="mono">/bookdrop</span> to stage
            it for review, or create a library in Settings.
          </>
        )
      }
    />
  )
}

function ErrorPanel({ message }: { message: string }) {
  return (
    <div className="rounded-lg border border-destructive/20 bg-destructive/10 p-4 text-sm text-destructive">
      {message}
    </div>
  )
}
