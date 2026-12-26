import { describe, expect, it } from "vitest"

import type { BookDetail } from "@/api/books"
import type { BookDraft, FormField } from "@/lib/book-form"
import { bookChanges, bookForm } from "@/lib/book-form"

const book: BookDetail = {
  id: "b1",
  libraryId: "l1",
  title: "Dune",
  author: "Frank Herbert",
  format: "EPUB",
  year: 1999,
  publishDate: "1999-05-01",
  description: "Spice.\n",
  isbn: "978-0",
  progress: 0,
  rating: 0,
  palette: "",
  genres: ["SF"],
  moods: [],
  tags: [],
  hasCover: false,
  addedAt: "",
  shelves: [],
}

/** A new value for every field, and what saving it alone should send. */
const edits: { [K in FormField]: [Required<BookDraft>[K], object] } = {
  title: [" Dune Messiah ", { title: "Dune Messiah" }],
  subtitle: ["Book Two", { subtitle: "Book Two" }],
  author: ["F. Herbert", { author: "F. Herbert" }],
  description: ["  Verse\n", { description: "  Verse\n" }],
  year: ["1969", { year: 1969 }],
  publishDate: ["", { publishDate: "" }],
  language: ["en", { language: "en" }],
  publisher: ["Ace", { publisher: "Ace" }],
  isbn13: ["9780441172696", { isbn: "9780441172696" }],
  isbn10: ["0441172695", { isbn10: "0441172695" }],
  series: ["Dune", { series: "Dune" }],
  seriesNum: ["2", { seriesNum: 2 }],
  seriesTotal: ["6", { seriesTotal: 6 }],
  genres: [["SF", "Epic"], { genres: ["SF", "Epic"] }],
  moods: [["dry"], { moods: ["dry"] }],
  tags: [["desert"], { tags: ["desert"] }],
  ageRating: ["12+", { ageRating: "12+" }],
  contentRating: ["PG", { contentRating: "PG" }],
  pages: ["256", { pages: 256 }],
  publicReviews: ["no", { publicReviews: false }],
}

describe("bookChanges", () => {
  it("sends nothing for a draft nobody typed in", () => {
    expect(bookChanges(book, {})).toEqual({ patch: {}, count: 0, errors: {} })
  })

  it.each(Object.entries(edits))("sends %s alone", (field, [value, patch]) => {
    expect(bookChanges(book, { [field]: value })).toEqual({
      patch,
      count: 1,
      errors: {},
    })
  })

  it("does not count a field put back, or a stray space", () => {
    expect(bookChanges(book, bookForm(book, {})).count).toBe(0)
    expect(bookChanges(book, { title: "Dune " }).count).toBe(0)
  })

  it("clears what was emptied", () => {
    const set = { ...book, pages: 412, publicReviews: true }
    expect(
      bookChanges(set, { pages: "", publicReviews: "", genres: [] }).patch
    ).toEqual({ pages: 0, publicReviewsClear: true, genres: [] })
  })

  it("judges what was typed, and not what is stored", () => {
    expect(bookChanges(book, { title: "x", isbn13: "978-0" }).errors).toEqual({})
    // Not a number, so nothing to send, and still worth saying.
    expect(bookChanges({ ...book, year: 0 }, { year: "abc" })).toMatchObject({
      count: 0,
      errors: { year: "Year must be a 4-digit number." },
    })
  })
})

it("shows the book as it stands wherever the draft is silent", () => {
  const draft: BookDraft = { title: "Mine" }
  const refetched = { ...book, title: "Theirs", author: "Theirs" }
  expect(bookForm(refetched, draft)).toMatchObject({
    title: "Mine",
    author: "Theirs",
  })
})
