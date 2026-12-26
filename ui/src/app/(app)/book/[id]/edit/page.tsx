"use client"

import { useEffect, useRef, useState } from "react"
import { useQueryClient } from "@tanstack/react-query"
import Link from "next/link"
import type { ReactNode } from "react"

import type { BookDetail, LockField } from "@/api/books"
import type { BookDraft, BookForm, FormField } from "@/lib/book-form"
import { bookQuery, bookQueryKey, patchBook } from "@/api/books"
import { useApiMutation } from "@/api/mutation"
import { useApiQuery } from "@/api/query"
import { bookChanges, bookForm, lockOf } from "@/lib/book-form"
import { Icon } from "@/components/Icon"
import { Notice } from "@/components/Notice"
import { ChipEditor } from "@/components/metadata/ChipEditor"
import { CoverPanel } from "@/components/metadata/CoverPanel"
import { FieldLockButton } from "@/components/metadata/FieldLockButton"
import { Button } from "@/components/ui/button"
import { Input } from "@/components/ui/input"
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select"
import { Skeleton } from "@/components/ui/skeleton"
import { Textarea } from "@/components/ui/textarea"
import { useAppRouter, useNavigationGuard } from "@/lib/navigation"
import { paths } from "@/lib/routes"
import { cn } from "@/lib/utils"
import { useRouteId } from "@/hooks/useRoute"

const AGE_RATINGS = ["All ages", "8+", "12+", "16+", "18+"] as const
const CONTENT_RATINGS = ["G", "PG", "PG-13", "R", "NC-17"] as const

type TextField = {
  [K in FormField]: string extends BookForm[K] ? K : never
}[FormField]

const TAG_SUGGESTIONS = [
  "Fiction",
  "Literary",
  "Essays",
  "Poetry",
  "Nonfiction",
  "History",
  "Philosophy",
  "Memoir",
] as const

export default function MetadataEditor() {
  const id = useRouteId()
  const book = useApiQuery(bookQuery(id))

  if (book.isLoading) {
    return <EditPageSkeleton />
  }
  // Not on isError: a refetch that fails still leaves the book, and taking
  // the editor away would take the draft with it.
  if (!book.data) {
    return (
      <div className="p-10">
        <p className="t-small">Book not found.</p>
      </div>
    )
  }
  // Keyed: a draft is one book's, and does not carry over.
  return <Editor key={book.data.id} book={book.data} />
}

function Editor({ book: b }: { book: BookDetail }) {
  const id = b.id
  const router = useAppRouter()
  const queryClient = useQueryClient()

  const [draft, setDraft] = useState<BookDraft>({})
  // The fields whose error is on show: the ones left with one, and all of
  // them once a save was refused. Typing in a field hides its own.
  const [judged, setJudged] = useState<Partial<Record<FormField, boolean>>>({})
  // Set during save's onSuccess so the route blocker doesn't fire on
  // the redirect — the closure captures the pre-render dirty state and
  // would prompt confirm() before the form re-renders clean.
  const savingRef = useRef(false)

  const form = bookForm(b, draft)
  const changes = bookChanges(b, draft)
  const isDirty = changes.count > 0

  // beforeUnload guard for tab close / hard refresh. The navigation
  // guard below handles in-app navigation.
  useEffect(() => {
    if (!isDirty) return
    const handler = (e: BeforeUnloadEvent) => {
      e.preventDefault()
      e.returnValue = ""
    }
    window.addEventListener("beforeunload", handler)
    return () => window.removeEventListener("beforeunload", handler)
  }, [isDirty])

  // Surfaces a confirm() before the route changes when the form is
  // dirty. The savingRef bypass lets the post-save navigation proceed
  // without prompting; the cleared draft won't have flushed by the time it
  // fires, so a plain isDirty check still reads dirty.
  useNavigationGuard(() => {
    if (savingRef.current) return false
    if (!isDirty) return false
    return !window.confirm("You have unsaved changes. Leave without saving?")
  })

  // Inline: a refused save is reported in the footer beside the button
  // that refused, which turns into "Retry save". The user is still in the
  // form with the edit in hand; a toast would repeat that sentence and
  // then take it away before they had fixed anything.
  const saveMut = useApiMutation(patchBook, {
    reportErrors: "inline",
    onSuccess: (updated) => {
      queryClient.setQueryData(bookQueryKey(id), updated)
      setDraft({})
      savingRef.current = true
      router.push(paths.book(id))
    },
  })

  const set = <K extends FormField>(k: K, v: BookForm[K]) => {
    setDraft((d) => ({ ...d, [k]: v }))
    setJudged((j) => ({ ...j, [k]: false }))
  }

  const onSave = () => {
    const refused = Object.keys(changes.errors) as Array<FormField>
    if (refused.length > 0) {
      setJudged(Object.fromEntries(refused.map((k) => [k, true])))
      return
    }
    saveMut.mutate({ id, patch: changes.patch })
  }

  const locked = (k: FormField) => {
    const lock = lockOf(k)
    return !!lock && !!b.locks?.[lock]
  }

  /** The row around a field: its error, and the lock that covers it. */
  const row = (k: FormField) => {
    const lock = lockOf(k)
    return {
      error: judged[k] ? changes.errors[k] : undefined,
      lock: lock && { bookId: id, field: lock, locked: locked(k) },
    }
  }

  /** A text input bound to a field. */
  const input = (k: TextField, className?: string) => ({
    value: form[k],
    onChange: (e: { target: { value: string } }) => set(k, e.target.value),
    onBlur: () => setJudged((j) => ({ ...j, [k]: true })),
    "aria-invalid": !!row(k).error,
    disabled: locked(k),
    className: cn(className, locked(k) && "opacity-60"),
  })

  /** A chip list bound to a field. */
  const chips = (k: "genres" | "moods" | "tags") => ({
    value: form[k],
    onChange: (v: Array<string>) => set(k, v),
    disabled: locked(k),
  })

  const error = saveMut.error

  return (
    <div className="fade-in">
      {/* Sticky top header — minimal toolbar */}
      <header className="sticky top-0 z-20 border-b border-(--color-rule-soft) bg-(--color-paper-1)/92 backdrop-blur">
        <div className="mx-auto flex max-w-[1180px] items-center gap-3 px-8 py-3">
          <Button variant="ghost" size="sm" asChild>
            <Link href={paths.book(id)}>
              <Icon name="arrow-left" size={14} /> Back to book
            </Link>
          </Button>
          <div className="grow" />
          <Button variant="outline" size="sm" asChild>
            <Link href={paths.bookFind(id)}>
              Find metadata online <Icon name="arrow-right" size={13} />
            </Link>
          </Button>
          <Button
            onClick={onSave}
            disabled={!isDirty || saveMut.isPending}
            size="sm"
          >
            {saveMut.isPending ? "Saving…" : "Save changes"}
          </Button>
        </div>
      </header>

      {/* Editorial title block */}
      <div className="border-b border-(--color-rule-soft) bg-(--color-paper-1)">
        <div className="mx-auto max-w-[1180px] px-8 pt-12 pb-10">
          <p className="t-micro mb-3">Editing metadata</p>
          <h1
            className="t-display max-w-[820px] text-(--color-ink-1)"
            style={{ fontWeight: 500 }}
          >
            {b.title}
          </h1>
          {b.author && (
            <p className="t-body mt-3 text-(--color-ink-2) italic">
              by {b.author}
            </p>
          )}
        </div>
      </div>

      {/* Two-column working area */}
      <div className="mx-auto max-w-[1180px] px-8 pt-12 pb-32">
        <div className="grid gap-12 lg:grid-cols-[240px_minmax(0,1fr)] lg:gap-16">
          <aside className="lg:sticky lg:top-[76px] lg:self-start">
            <CoverPanel book={b} />
          </aside>

          <div className="max-w-[640px] min-w-0">
            <FormSection title="Title & author">
              <FieldRow label="Title" {...row("title")}>
                <Input {...input("title")} />
              </FieldRow>
              <FieldRow label="Subtitle" {...row("subtitle")}>
                <Input placeholder="—" {...input("subtitle")} />
              </FieldRow>
              <FieldRow label="Author" {...row("author")}>
                <Input {...input("author")} />
              </FieldRow>
            </FormSection>

            <FormSection title="Description">
              <FieldRow label="Description" {...row("description")}>
                <Textarea
                  rows={8}
                  {...input(
                    "description",
                    "min-h-[220px] resize-y font-serif text-[15px] leading-relaxed"
                  )}
                />
              </FieldRow>
            </FormSection>

            <FormSection title="Publication">
              <FieldRow label="Publisher" {...row("publisher")}>
                <Input {...input("publisher")} />
              </FieldRow>
              <div className="grid gap-4 md:grid-cols-2">
                <FieldRow label="Publish date" {...row("publishDate")}>
                  <Input type="date" {...input("publishDate")} />
                </FieldRow>
                <FieldRow label="Year" {...row("year")}>
                  <Input inputMode="numeric" {...input("year")} />
                </FieldRow>
                <FieldRow label="Language" {...row("language")}>
                  <Input placeholder="en" {...input("language", "mono")} />
                </FieldRow>
                <FieldRow label="Pages" {...row("pages")}>
                  <Input inputMode="numeric" placeholder="—" {...input("pages")} />
                </FieldRow>
              </div>
            </FormSection>

            <FormSection title="Identifiers">
              <div className="grid gap-4 md:grid-cols-2">
                <FieldRow label="ISBN-13" {...row("isbn13")}>
                  <Input {...input("isbn13", "mono")} />
                </FieldRow>
                <FieldRow label="ISBN-10" {...row("isbn10")}>
                  <Input {...input("isbn10", "mono")} />
                </FieldRow>
              </div>
            </FormSection>

            <FormSection title="Series">
              <div className="grid grid-cols-1 gap-4 md:grid-cols-[2fr_1fr_1fr]">
                <FieldRow label="Series name" {...row("series")}>
                  <Input placeholder="—" {...input("series")} />
                </FieldRow>
                <FieldRow label="Book #" {...row("seriesNum")}>
                  <Input inputMode="numeric" placeholder="—" {...input("seriesNum")} />
                </FieldRow>
                <FieldRow label="Total" {...row("seriesTotal")}>
                  <Input inputMode="numeric" placeholder="—" {...input("seriesTotal")} />
                </FieldRow>
              </div>
            </FormSection>

            <FormSection title="Categories & tags">
              <FieldRow label="Genres" {...row("genres")}>
                <ChipEditor
                  {...chips("genres")}
                  placeholder="Add a genre and press Enter"
                />
              </FieldRow>
              <FieldRow label="Moods" {...row("moods")}>
                <ChipEditor
                  {...chips("moods")}
                  placeholder="Hopeful, reflective…"
                />
              </FieldRow>
              <FieldRow label="Tags" {...row("tags")}>
                <ChipEditor
                  {...chips("tags")}
                  placeholder="Add a tag and press Enter"
                  suggestions={TAG_SUGGESTIONS}
                />
              </FieldRow>
            </FormSection>

            <FormSection title="Ratings">
              <div className="grid gap-4 md:grid-cols-3">
                <FieldRow label="Age rating">
                  <Select
                    value={form.ageRating}
                    onValueChange={(v) =>
                      set("ageRating", v === "__none" ? "" : v)
                    }
                  >
                    <SelectTrigger>
                      <SelectValue placeholder="—" />
                    </SelectTrigger>
                    <SelectContent>
                      <SelectItem value="__none">—</SelectItem>
                      {AGE_RATINGS.map((r) => (
                        <SelectItem key={r} value={r}>
                          {r}
                        </SelectItem>
                      ))}
                    </SelectContent>
                  </Select>
                </FieldRow>
                <FieldRow label="Content rating">
                  <Select
                    value={form.contentRating}
                    onValueChange={(v) =>
                      set("contentRating", v === "__none" ? "" : v)
                    }
                  >
                    <SelectTrigger>
                      <SelectValue placeholder="—" />
                    </SelectTrigger>
                    <SelectContent>
                      <SelectItem value="__none">—</SelectItem>
                      {CONTENT_RATINGS.map((r) => (
                        <SelectItem key={r} value={r}>
                          {r}
                        </SelectItem>
                      ))}
                    </SelectContent>
                  </Select>
                </FieldRow>
                <FieldRow label="Public reviews">
                  <Select
                    value={
                      form.publicReviews === "" ? "__none" : form.publicReviews
                    }
                    onValueChange={(v) =>
                      set(
                        "publicReviews",
                        (v === "__none" ? "" : v) as BookForm["publicReviews"]
                      )
                    }
                  >
                    <SelectTrigger>
                      <SelectValue placeholder="No value" />
                    </SelectTrigger>
                    <SelectContent>
                      <SelectItem value="__none">No value</SelectItem>
                      <SelectItem value="yes">Allowed</SelectItem>
                      <SelectItem value="no">Blocked</SelectItem>
                    </SelectContent>
                  </Select>
                </FieldRow>
              </div>
            </FormSection>
          </div>
        </div>
      </div>

      {/* Sticky bottom save bar */}
      <footer className="sticky bottom-0 z-20 border-t border-(--color-rule-soft) bg-(--color-paper-1)/92 backdrop-blur">
        <div className="mx-auto flex max-w-[1180px] items-center gap-3 px-8 py-3">
          <div className="flex items-center gap-2">
            <span
              aria-hidden
              className={
                "inline-block h-1.5 w-1.5 rounded-full " +
                (isDirty
                  ? "bg-(--color-editorial-accent)"
                  : "bg-(--color-ink-4)")
              }
            />
            <span className="t-small">
              {isDirty
                ? `${changes.count} unsaved change${changes.count === 1 ? "" : "s"}`
                : "No changes"}
            </span>
          </div>
          {error && <Notice>{error.message}</Notice>}
          <div className="grow" />
          <Button
            variant="ghost"
            size="sm"
            disabled={!isDirty || saveMut.isPending}
            onClick={() => {
              setDraft({})
              setJudged({})
            }}
          >
            Discard
          </Button>
          <Button
            onClick={onSave}
            disabled={!isDirty || saveMut.isPending}
            size="sm"
          >
            {saveMut.isPending
              ? "Saving…"
              : error
                ? "Retry save"
                : "Save changes"}
          </Button>
        </div>
      </footer>
    </div>
  )
}

function EditPageSkeleton() {
  return (
    <div className="mx-auto max-w-[760px] p-10 fade-in">
      <Skeleton className="mb-6 h-8 w-1/2" />
      <Skeleton className="mb-10 h-[240px] w-[160px]" />
      {[1, 2, 3, 4].map((i) => (
        <div key={i} className="mb-10">
          <Skeleton className="mb-4 h-4 w-32" />
          <Skeleton className="mb-3 h-9 w-full" />
          <Skeleton className="h-9 w-full" />
        </div>
      ))}
    </div>
  )
}

function FormSection({
  title,
  children,
}: {
  title: string
  children: ReactNode
}) {
  return (
    <section className="mb-10 border-b border-(--color-rule-soft) pb-8 last:border-b-0">
      <h2
        className="mb-5 font-serif text-[22px] text-(--color-ink-1)"
        style={{ fontWeight: 500 }}
      >
        {title}
      </h2>
      <div className="flex flex-col gap-4">{children}</div>
    </section>
  )
}

function FieldRow({
  label,
  children,
  lock,
  error,
}: {
  label: string
  children: ReactNode
  lock?: { bookId: string; field: LockField; locked: boolean }
  error?: string
}) {
  return (
    <div>
      <div className="t-label mb-1.5 flex items-center gap-2">
        <span>{label}</span>
        {lock && (
          <FieldLockButton
            bookId={lock.bookId}
            field={lock.field}
            locked={lock.locked}
          />
        )}
      </div>
      {children}
      {error && (
        <p className="t-small mt-1 text-(--color-accent-ink)" role="alert">
          {error}
        </p>
      )}
    </div>
  )
}
