import { useState } from "react"

import type { ApiError } from "@/api/client"
import type { BookGuide, ReadingGuide } from "@/api/guides"
import { artifactView, pollWhile, pollWhileMoving } from "@/lib/artifactRun"
import { bookGuideQuery, generateBookGuide, saveBookGuide } from "@/api/guides"
import { bookMarkdownQuery } from "@/api/markdown"
import { useApiMutation } from "@/api/mutation"
import { useApiQuery } from "@/api/query"
import { messageForCode, useViewer } from "@/lib/affordance"
import { isConvertibleFormat } from "@/lib/formats"
import { Button } from "@/components/ui/button"
import { Icon } from "@/components/Icon"

// The four questions a reader has before committing to a book. Order is
// deliberate: what it is, then whether it is for you, then what it does.
const SECTIONS: Array<{ key: keyof EditDraft; label: string }> = [
  { key: "about", label: "What it's about" },
  { key: "audience", label: "Who it's for" },
  { key: "notFor", label: "Who should skip it" },
  { key: "problems", label: "Problems it solves" },
]

type EditDraft = {
  about: string
  audience: string
  notFor: string
  problems: string
}

function toDraft(g: ReadingGuide): EditDraft {
  return {
    about: g.about,
    audience: g.audience,
    notFor: g.notFor,
    problems: g.problems,
  }
}

export function ReadingGuidePanel({
  bookId,
  format = "",
}: {
  bookId: string
  format?: string
}) {
  const viewer = useViewer()

  // guide.updated announces a finished guide; the poll is for a try that
  // fails, which announces nothing.
  const guide = useApiQuery(
    bookGuideQuery(bookId),
    pollWhile<BookGuide>((d) => d?.generating === true)
  )

  // A Convertible-format book's guide feeds on its Markdown rendition
  // (ADR-0033), so this panel is where a conversion that failed after
  // the guide was enqueued must surface — the job dies quietly in the
  // queue, and without this the panel would show "no guide yet" forever
  // with the reason sitting unread on the rendition row.
  const convertible = isConvertibleFormat(format)
  // pollWhileMoving is the fix for the panel that hung forever on
  // "Converting…": there was no refetchInterval here, so the one
  // transition this panel exists to observe could never arrive (#350).
  const markdown = useApiQuery(bookMarkdownQuery(bookId), {
    enabled: convertible,
    ...pollWhileMoving(),
  })

  const [editing, setEditing] = useState(false)
  const [draft, setDraft] = useState<EditDraft | null>(null)

  const generateMut = useApiMutation(generateBookGuide, {
    // 202: the work is queued. The guide.updated SSE event busts the
    // cache when it lands, so there is nothing to refetch here.
    successToast: "Generating. This can take a minute.",
    // One sentence per code, from lib/affordance.ts, rather than a
    // ternary that only this panel knows about (#171).
    errorToast: (err: ApiError) =>
      messageForCode(err.code, err.message, viewer),
  })

  const saveMut = useApiMutation(saveBookGuide, {
    successToast: "Reading guide saved.",
    onSuccess: () => {
      setEditing(false)
      setDraft(null)
    },
  })

  if (guide.isLoading) {
    return <p className="t-small">Loading…</p>
  }

  const g = guide.data?.guide
  const generating = guide.data?.generating === true
  const guideFailed = guide.data?.error && (
    <p className="t-small" style={{ color: "var(--color-accent-ink)" }}>
      The last try failed: {guide.data.error}
    </p>
  )

  const mdView = artifactView(markdown.data)
  // Verbatim, per the loud-failure rule: the worker's words are the thing
  // the admin has to act on.
  const conversionFailed = mdView.failed && (
    <p className="t-small" style={{ color: "var(--color-accent-ink)" }}>
      Book text conversion failed: {mdView.error ?? "no further detail"}
    </p>
  )
  if (!g && convertible && mdView.failed) {
    return (
      <div style={{ display: "flex", flexDirection: "column", gap: 10, maxWidth: 640 }}>
        {conversionFailed}
        {viewer.isAdmin && (
          <div>
            <Button
              variant="outline"
              size="sm"
              disabled={generateMut.isPending}
              onClick={() => generateMut.mutate(bookId)}
            >
              <Icon name="sparkle" size={14} /> Retry reading guide
            </Button>
          </div>
        )}
      </div>
    )
  }

  if (!g && convertible && mdView.moving) {
    return (
      <p className="t-small">
        Converting the book's text for guide generation. This can take a
        moment.
      </p>
    )
  }

  if (!g && generating) {
    return (
      <p className="t-small">
        Writing the reading guide. This can take a minute.
      </p>
    )
  }

  if (!g) {
    if (!viewer.isAdmin) {
      return (
        <p className="t-small">
          No reading guide yet. An administrator can generate one; it asks a
          language model and spends the instance's key, so it is theirs to
          start.
        </p>
      )
    }
    return (
      <div style={{ display: "flex", flexDirection: "column", gap: 10, maxWidth: 640 }}>
        <p className="t-small">
          No reading guide yet. Generating one asks a language model what this
          book is about, who it suits, and who should skip it.
        </p>
        {guideFailed}
        <div>
          <Button
            variant="outline"
            size="sm"
            disabled={generateMut.isPending}
            onClick={() => generateMut.mutate(bookId)}
          >
            <Icon name="sparkle" size={14} /> Generate reading guide
          </Button>
        </div>
      </div>
    )
  }

  return (
    <div style={{ display: "flex", flexDirection: "column", gap: 16, maxWidth: 640 }}>
      {editing && draft ? (
        <form
          onSubmit={(e) => {
            e.preventDefault()
            saveMut.mutate({ id: bookId, edit: draft })
          }}
          style={{ display: "flex", flexDirection: "column", gap: 12 }}
        >
          {SECTIONS.map((s) => (
            <label key={s.key} style={{ display: "flex", flexDirection: "column", gap: 4 }}>
              <span className="t-small" style={{ fontWeight: 500 }}>
                {s.label}
              </span>
              <textarea
                value={draft[s.key]}
                onChange={(e) => setDraft({ ...draft, [s.key]: e.target.value })}
                rows={3}
                style={{
                  width: "100%",
                  padding: 8,
                  border: "1px solid var(--color-rule-soft)",
                  borderRadius: 6,
                  font: "inherit",
                  resize: "vertical",
                }}
              />
            </label>
          ))}
          <div style={{ display: "flex", gap: 8 }}>
            <Button type="submit" size="sm" disabled={saveMut.isPending}>
              Save
            </Button>
            <Button
              type="button"
              variant="ghost"
              size="sm"
              onClick={() => {
                setEditing(false)
                setDraft(null)
              }}
            >
              Cancel
            </Button>
          </div>
        </form>
      ) : (
        SECTIONS.map((s) => {
            const text = g[s.key]
            if (!text) return null
            return (
              <section key={s.key}>
                <h4 className="t-small" style={{ fontWeight: 600, marginBottom: 4 }}>
                  {s.label}
                </h4>
                <p style={{ margin: 0, lineHeight: 1.55 }}>{text}</p>
              </section>
            )
          })
      )}

      <GuideProvenance guide={g} />

      {/* Regenerate reads a new conversion, so say when that one failed:
          the guide above is still the old one. */}
      {viewer.isAdmin && !editing && conversionFailed}
      {!editing && guideFailed}
      {viewer.isAdmin && !editing && (
        <div style={{ display: "flex", gap: 8 }}>
          <Button
            variant="outline"
            size="sm"
            onClick={() => {
              setDraft(toDraft(g))
              setEditing(true)
            }}
          >
            Edit
          </Button>
          <Button
            variant="ghost"
            size="sm"
            disabled={generateMut.isPending || generating}
            onClick={() => generateMut.mutate(bookId)}
          >
            {generating ? "Writing a new guide…" : "Regenerate"}
          </Button>
        </div>
      )}
    </div>
  )
}

// GuideProvenance is the honest part of the panel. A metadata-only guide
// was written without the book — the model leaned on whatever it already
// knew about the title, which for an obscure or self-published book is
// close to nothing. Saying so is the whole reason source_kind is stored
// (ADR-0024 §2).
function GuideProvenance({ guide }: { guide: ReadingGuide }) {
  const metadataOnly = guide.sourceKind === "metadata"
  return (
    <p
      className="t-small"
      style={{
        margin: 0,
        paddingTop: 10,
        borderTop: "1px dashed var(--color-rule-soft)",
        color: metadataOnly ? "var(--color-warn-ink)" : undefined,
      }}
    >
      {guide.editedByUser ? (
        <>Edited by hand.</>
      ) : metadataOnly ? (
        <>
          Written from catalog metadata only: the model did not read this book,
          so treat specifics with care.
        </>
      ) : (
        <>Written from the book's own text.</>
      )}
      {guide.model && !guide.editedByUser ? <> · {guide.model}</> : null}
    </p>
  )
}
