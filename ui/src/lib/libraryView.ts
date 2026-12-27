import type { BooksQuery, Library, ShelvesPayload } from "@/api/books"
import { volumes } from "@/lib/format"
import type { LibrarySearch } from "@/lib/routes"

/** How many books the library page asks for at a time. */
export const LIBRARY_WINDOW = 500

/** One thing the library page is showing: what to ask for and what to call it. */
export type LibraryView = {
  request: BooksQuery
  title: string
  subtitle: string
  /** The shelf's own icon, when the view is a shelf. */
  icon?: string
  /** What to say when nothing matches. */
  empty: { title: string; body?: string }
}

/**
 * The library page's view, read from its URL.
 *
 * One function for the request and for every word about it, so they cannot
 * describe different books. The page used to work each out separately: from
 * Unshelved, opening a shelf in the command palette listed the shelf under
 * the title "Unshelved", and the format chips did nothing on a shelf.
 */
export function libraryView(
  search: LibrarySearch,
  shelves: ShelvesPayload | undefined,
  libraries: Array<Library> | undefined
): LibraryView {
  const view = {
    ...named(search, shelves, libraries),
    request: {
      shelf: search.shelf,
      unshelved: search.unshelved === "1" || undefined,
      library: search.library,
      format: search.format ? [search.format] : undefined,
      // The UI says "added" for what the server calls "recent".
      sort: search.sort === "added" ? "recent" : (search.sort ?? "title"),
    } satisfies BooksQuery,
  }
  if (!search.format) return view
  return {
    ...view,
    empty: {
      title: `No ${search.format} books here.`,
      body: "Choose another format, or all of them.",
    },
  }
}

function named(
  search: LibrarySearch,
  shelves: ShelvesPayload | undefined,
  libraries: Array<Library> | undefined
): Omit<LibraryView, "request"> {
  const library = libraries?.find((l) => l.slug === search.library)
  // A shelf or Unshelved can be narrowed to one library. The counts below
  // are for the whole shelf, so they are left out then.
  const within = library ? ` in ${library.name}` : ""

  if (search.shelf) {
    const shelf = shelves?.shelves.find((s) => s.slug === search.shelf)
    if (!shelf) {
      return { title: "Shelf", subtitle: "", empty: { title: "An empty shelf." } }
    }
    return {
      title: shelf.name + within,
      subtitle:
        shelf.slug === "reading"
          ? "Books with a ribbon still in them."
          : shelf.slug === "finished"
            ? "Shelved, loved, occasionally revisited."
            : within
              ? ""
              : `${volumes(shelf.bookCount)} on this shelf.`,
      icon: shelf.icon,
      empty: {
        title: "An empty shelf.",
        body: shelf.isSmart
          ? "No book matches this shelf's rules."
          : "Books are added to a shelf from their own page.",
      },
    }
  }
  if (search.unshelved) {
    const n = shelves?.unshelvedCount ?? 0
    return {
      title: `Unshelved${within}`,
      subtitle: within
        ? "Books waiting to be shelved."
        : n === 0
          ? "All books are shelved."
          : `${n} ${n === 1 ? "book" : "books"} waiting to be shelved.`,
      empty: {
        title: "Every book has a home.",
        body: "Nothing to surface here. Every book in your library is already shelved.",
      },
    }
  }
  const empty = { title: "An empty stack." }
  if (search.library) {
    return {
      title: library?.name ?? "Library",
      subtitle: library ? `${volumes(library.bookCount)} in this library.` : "",
      empty,
    }
  }
  return {
    title: "All Books",
    subtitle: "Your complete collection across every library.",
    empty,
  }
}
