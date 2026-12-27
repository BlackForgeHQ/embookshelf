import type { QueryKey } from "@tanstack/react-query"

import { annotationsQueryKey, recentAnnotationsQueryKey } from "./annotations"
import { bookAudiobookQueryKey } from "./audiobooks"
import {
  bookDetailsQueryKey,
  bookQueryKey,
  booksQueryKey,
  librariesQueryKey,
  shelvesQueryKey,
} from "./books"
import { converterCoverageQueryKey } from "./converter"
import { guideEstimateQueryKey } from "./guides"
import { searchesQueryKey } from "./search"
import {
  instanceInfoQueryKey,
  instanceSummaryQueryKey,
  settingsLibrariesQueryKey,
} from "./settings"
import { statsQueryKey } from "./stats"

// What happened, and every read that shows it. A mutation and a server event
// name the fact; which reads are built on it is said here and nowhere else.
// Each used to keep its own list, and the reads that depend on a book from a
// distance — a smart shelf's count, above all — were on none of them.
//
// Add a read: put its key in each fact that changes its answer. Only what is
// on screen reloads; the rest is marked, and reloads when it is next opened.
//
// The api modules import this one and it imports their keys, so nothing here
// may run while the modules load: facts are functions, and `invalidates`
// calls them from a closure.
type Reads = ReadonlyArray<QueryKey>

/** A book's details, its cover, or how far it has been read. */
export const bookChanged = (id: string): Reads => [
  bookQueryKey(id),
  booksQueryKey(),
  // A smart shelf's rule may ask about any of it.
  shelvesQueryKey,
  statsQueryKey,
  searchesQueryKey,
  // The Notebook shows each note under its book.
  recentAnnotationsQueryKey,
]

/** Books or libraries came or went. */
export const collectionChanged = (): Reads => [
  booksQueryKey(),
  librariesQueryKey,
  settingsLibrariesQueryKey,
  shelvesQueryKey,
  statsQueryKey,
  searchesQueryKey,
  instanceSummaryQueryKey,
  instanceInfoQueryKey,
  // A book takes its notes with it.
  annotationsQueryKey,
  converterCoverageQueryKey,
  guideEstimateQueryKey,
]

/**
 * A shelf came, went or changed: its name, its rule, its address, its books.
 * `slug` narrows the listings to that shelf's own, for a change to somebody
 * else's shared shelf, which can move no other.
 */
export const shelvesChanged = (slug?: string): Reads => [
  shelvesQueryKey,
  booksQueryKey(slug ? { shelf: slug } : {}),
  // A book says which shelves it is on, by address.
  bookDetailsQueryKey,
  statsQueryKey,
  searchesQueryKey,
]

/** A book's narration was finished, stopped or deleted. */
export const narrationChanged = (id: string): Reads => [
  bookAudiobookQueryKey(id),
  // The finished audio is one of the book's files, and brings its chapters.
  bookQueryKey(id),
]
