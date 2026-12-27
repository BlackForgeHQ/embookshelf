// ui/src/components/metadata/CompareApplyPanel.tsx
import { useState } from "react"
import { useQueryClient } from "@tanstack/react-query"

import type { BookDetail } from "@/api/books"
import type { ApplyMatchBody, EnrichMatch, MatchChange } from "@/api/enrich"
import { bookQueryKey } from "@/api/books"
import {
  PROVIDER_LABELS,
  applyEnrichmentMatch,
  matchPreviewQuery,
} from "@/api/enrich"
import { useApiMutation } from "@/api/mutation"
import { useApiQuery } from "@/api/query"
import { Button } from "@/components/ui/button"
import { Checkbox } from "@/components/ui/checkbox"
import { Icon } from "@/components/Icon"
import { Notice } from "@/components/Notice"

type Field = MatchChange["field"]

// What each field is called, and the part of the match that fills it. What a
// match changes, and what a lock keeps out, is the server's to say.
const FIELDS: Record<Field, { label: string; from: keyof ApplyMatchBody }> = {
  title: { label: "Title", from: "title" },
  author: { label: "Author(s)", from: "authors" },
  description: { label: "Description", from: "description" },
  publisher: { label: "Publisher", from: "publisher" },
  year: { label: "Year", from: "year" },
  isbn: { label: "ISBN-13", from: "isbn" },
  isbn10: { label: "ISBN-10", from: "isbn" },
  series: { label: "Series", from: "series" },
  language: { label: "Language", from: "language" },
  categories: { label: "Categories", from: "categories" },
  cover: { label: "Cover", from: "coverUrl" },
}

/** The match cut down to the chosen fields. The rest of the book stays. */
export function buildApplyBody(
  match: EnrichMatch,
  fields: ReadonlyArray<Field>
): ApplyMatchBody {
  const chosen = new Set<string>(fields.map((f) => FIELDS[f].from))
  return {
    ...Object.fromEntries(
      Object.entries(match).filter(([key]) => chosen.has(key))
    ),
    source: match.source,
    sourceId: match.sourceId,
    applyCover: fields.includes("cover"),
  }
}

/** Give it a `key` per match: what the user unticked was about that match. */
export function CompareApplyPanel({
  book,
  match,
  onClose,
  onApplied,
}: {
  book: BookDetail
  match: EnrichMatch
  onClose: () => void
  onApplied: () => void
}) {
  const queryClient = useQueryClient()
  const preview = useApiQuery(matchPreviewQuery(book.id, match))
  // Only what was unticked is kept, so it survives a reload of the preview.
  const [skipped, setSkipped] = useState<ReadonlyArray<Field>>([])
  const rows = (preview.data ?? []).map((r) => ({
    ...r,
    label: FIELDS[r.field].label,
    checked: !r.locked && !skipped.includes(r.field),
  }))
  const chosen = rows.filter((r) => r.checked).map((r) => r.field)

  const applyMut = useApiMutation(applyEnrichmentMatch, {
    successToast: () => {
      const provider = PROVIDER_LABELS[match.source] ?? match.source
      return `Metadata applied from ${provider}.`
    },
    errorToast: (err) => err.message || "Apply failed.",
    onSuccess: (fresh) => {
      queryClient.setQueryData(bookQueryKey(book.id), fresh)
      onApplied()
    },
  })

  const toggle = (field: Field, next: boolean) =>
    setSkipped((prev) =>
      next ? prev.filter((f) => f !== field) : [...prev, field]
    )

  return (
    <aside
      aria-label="Compare and apply"
      className="flex h-full w-[320px] flex-col border-l border-(--color-rule-soft) bg-(--color-paper-0)"
    >
      <header className="flex items-center justify-between border-b border-(--color-rule-soft) p-4">
        <div>
          <div className="t-label">Compare & apply</div>
          <div className="t-small mt-1 italic">
            from {PROVIDER_LABELS[match.source] ?? match.source}
          </div>
        </div>
        <button
          type="button"
          aria-label="Close compare panel"
          onClick={onClose}
          className="cursor-pointer text-(--color-ink-3) hover:text-(--color-ink-1)"
        >
          <Icon name="close" size={14} />
        </button>
      </header>

      <div className="flex flex-1 flex-col gap-3 overflow-y-auto p-4">
        {preview.isPending && <p className="t-small italic">Comparing…</p>}
        {preview.error && <Notice>{preview.error.message}</Notice>}
        {preview.data?.length === 0 && (
          <p className="t-small italic">
            The book already says everything this match does.
          </p>
        )}
        {rows.map((r) => (
          <div
            key={r.field}
            className="rounded-[3px] border border-(--color-rule-soft) p-3"
          >
            <label className="mb-2 flex items-center justify-between gap-3">
              <span className="t-label flex items-center gap-1.5">
                {r.label}
                {r.locked && <Icon name="lock" size={10} />}
              </span>
              <Checkbox
                checked={r.checked}
                disabled={r.locked}
                onCheckedChange={(c) => toggle(r.field, c === true)}
                aria-label={`Apply ${r.label}`}
              />
            </label>
            {r.field === "cover" ? (
              <div className="flex gap-3">
                <div className="flex-1">
                  <div className="t-micro mb-1">Current</div>
                  {book.hasCover ? (
                    <img
                      src={`/api/v1/books/${book.id}/cover`}
                      alt=""
                      className="h-[120px] w-[80px] bg-(--color-paper-2) object-cover"
                    />
                  ) : (
                    <div className="t-small italic">—</div>
                  )}
                </div>
                <div className="flex-1">
                  <div className="t-micro mb-1">New</div>
                  <img
                    src={r.next}
                    alt=""
                    className="h-[120px] w-[80px] bg-(--color-paper-2) object-cover"
                  />
                </div>
              </div>
            ) : (
              <div className="flex flex-col gap-1.5">
                <div>
                  <div className="t-micro mb-0.5">Current</div>
                  <div className="line-clamp-3 text-[13px] text-(--color-ink-2)">
                    {r.current || <span className="italic">—</span>}
                  </div>
                </div>
                <div>
                  <div className="t-micro mb-0.5">New</div>
                  <div className="line-clamp-3 text-[13px] text-(--color-ink-1)">
                    {r.next || <span className="italic">—</span>}
                  </div>
                </div>
              </div>
            )}
          </div>
        ))}
      </div>

      <footer className="flex items-center justify-between gap-2 border-t border-(--color-rule-soft) p-4">
        <span className="t-small">
          {chosen.length} field{chosen.length === 1 ? "" : "s"} selected
        </span>
        <div className="flex gap-2">
          <Button
            variant="ghost"
            size="sm"
            onClick={onClose}
            disabled={applyMut.isPending}
          >
            Cancel
          </Button>
          <Button
            size="sm"
            onClick={() =>
              applyMut.mutate({
                bookId: book.id,
                body: buildApplyBody(match, chosen),
              })
            }
            disabled={applyMut.isPending || chosen.length === 0}
          >
            {applyMut.isPending ? "Applying…" : "Apply selected"}
          </Button>
        </div>
      </footer>
    </aside>
  )
}
