import type { BookDetail, BookPatch, LockField } from "@/api/books"
import {
  validateIsbn10,
  validateIsbn13,
  validatePages,
  validateYear,
} from "@/lib/metadata-validators"

// The metadata edit as a draft: what the user typed, over the book as it
// stands. A field nobody touched is not in the draft, so it is not sent,
// and it keeps following the book when a refetch brings a newer one.
//
// The form used to send all twenty fields with every save. That undid
// whatever auto-enrich or another tab had changed since it was opened, and
// it undid some of its own edits: the server takes the year from a publish
// date, so a new year lost to the old date that went along with it.

/** One editable field: how it leaves the book, and how it goes back. */
type Field<T> = {
  read: (b: BookDetail) => T
  write: (v: T) => BookPatch
  /** The lock that covers it, where the lock vocabulary has one. */
  lock?: LockField
  validate?: (v: T) => string | null
}

type KeysOf<T> = {
  [K in keyof BookPatch]-?: NonNullable<BookPatch[K]> extends T ? K : never
}[keyof BookPatch] &
  keyof BookDetail

type FieldOptions<T> = Pick<Field<T>, "lock" | "validate">

const text = (
  key: KeysOf<string>,
  { trim = true, ...options }: FieldOptions<string> & { trim?: boolean } = {}
): Field<string> => ({
  read: (b) => b[key] ?? "",
  write: (v) => ({ [key]: trim ? v.trim() : v }),
  ...options,
})

/** Zero is how the book says a number is not set. */
const number = (
  key: KeysOf<number>,
  options: FieldOptions<string> = {}
): Field<string> => ({
  read: (b) => (b[key] ? String(b[key]) : ""),
  write: (v) => ({ [key]: Number.parseInt(v, 10) || 0 }),
  ...options,
})

const list = (
  key: KeysOf<Array<string>>,
  options: FieldOptions<Array<string>>
): Field<Array<string>> => ({
  read: (b) => b[key],
  write: (v) => ({ [key]: v }),
  ...options,
})

/** Tri-state: "" is "No value", which the patch spells as a clear. */
const publicReviews: Field<"" | "yes" | "no"> = {
  read: (b) =>
    b.publicReviews === true ? "yes" : b.publicReviews === false ? "no" : "",
  write: (v) =>
    v === "" ? { publicReviewsClear: true } : { publicReviews: v === "yes" },
}

const FIELDS = {
  title: text("title", { lock: "title" }),
  subtitle: text("subtitle", { lock: "subtitle" }),
  author: text("author", { lock: "author" }),
  description: text("description", { lock: "description", trim: false }),
  year: number("year", { validate: validateYear }),
  publishDate: text("publishDate", { lock: "publishDate" }),
  language: text("language", { lock: "language" }),
  publisher: text("publisher", { lock: "publisher" }),
  isbn13: text("isbn", { lock: "isbn", validate: validateIsbn13 }),
  isbn10: text("isbn10", { lock: "isbn10", validate: validateIsbn10 }),
  series: text("series", { lock: "series" }),
  seriesNum: number("seriesNum"),
  seriesTotal: number("seriesTotal"),
  genres: list("genres", { lock: "genres" }),
  moods: list("moods", { lock: "moods" }),
  tags: list("tags", { lock: "tags" }),
  ageRating: text("ageRating"),
  contentRating: text("contentRating"),
  pages: number("pages", { lock: "pages", validate: validatePages }),
  publicReviews,
}

export type FormField = keyof typeof FIELDS

/** What the inputs hold: strings, lists of chips, and one tri-state. */
export type BookForm = {
  [K in FormField]: ReturnType<(typeof FIELDS)[K]["read"]>
}

/** The fields the user has touched, as they left them. */
export type BookDraft = Partial<BookForm>

const fields: { [K in FormField]: Field<BookForm[K]> } = FIELDS
const names = Object.keys(FIELDS) as Array<FormField>

/** The book with the draft over it: what the form shows. */
export function bookForm(book: BookDetail, draft: BookDraft): BookForm {
  const stored = Object.fromEntries(names.map((k) => [k, fields[k].read(book)]))
  return { ...(stored as BookForm), ...draft }
}

const same = (a: unknown, b: unknown) =>
  JSON.stringify(a) === JSON.stringify(b)

export type BookChanges = {
  /** Only what differs from the book. */
  patch: BookPatch
  count: number
  /** Why an edited field cannot be saved. A stored value is not judged. */
  errors: Partial<Record<FormField, string>>
}

/** What saving the draft would do to the book. */
export function bookChanges(book: BookDetail, draft: BookDraft): BookChanges {
  const out: BookChanges = { patch: {}, count: 0, errors: {} }
  const collect = <K extends FormField>(k: K) => {
    const { read, write, validate } = fields[k]
    const value = draft[k] as BookForm[K] | undefined
    const stored = read(book)
    if (value === undefined || same(value, stored)) return
    const error = validate?.(value)
    if (error) out.errors[k] = error
    // Compared as sent, so a stray space is not a change.
    const patch = write(value)
    if (same(patch, write(stored))) return
    Object.assign(out.patch, patch)
    out.count++
  }
  names.forEach(collect)
  return out
}

/** The lock that covers a field, if one does. */
export const lockOf = (k: FormField): LockField | undefined => fields[k].lock
