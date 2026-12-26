import type { ApiError } from "@/api/client"
import { bookEpubQuery, generateBookEpub } from "@/api/epub"
import { bookMarkdownQuery } from "@/api/markdown"
import { useApiMutation } from "@/api/mutation"
import { useApiQuery } from "@/api/query"
import { Icon } from "@/components/Icon"
import { Button } from "@/components/ui/button"
import { artifactView, pollWhileMoving } from "@/lib/artifactRun"
import { isConvertibleFormat } from "@/lib/formats"
import { formatBytes, formatMissingPages } from "@/lib/format"

// VersionRows is the Versions tab's file list: every way this book
// exists as bytes, each row downloadable. Two sources feed it — the
// primary file (a files row, served by /books/:id/file) and the
// Markdown rendition (deliberately NOT a files row, ADR-0033 §4, so it
// comes from its own status endpoint and its own download route).
export function VersionRows({
  bookId,
  title,
  format,
  isAdmin = false,
}: {
  bookId: string
  title: string
  format: string
  isAdmin?: boolean
}) {
  // The rendition row appears only when ready: Versions lists artifacts
  // that exist, not work in flight — pending/failed live on the guide
  // tab and the settings card. It polls all the same, so a conversion
  // Generate EPUB starts below adds its row when it lands.
  const markdown = useApiQuery(bookMarkdownQuery(bookId), pollWhileMoving())
  const md = artifactView(markdown.data).ready ? markdown.data : null

  const convertible = isConvertibleFormat(format)
  // The generated EPUB does show its in-flight and failed states here —
  // unlike the markdown, the button that started the chain lives in
  // this section, so this is where its outcome must land (ADR-0034).
  // The status vocabulary is lib/artifactRun's (#350): the view and
  // the poll come from the module, not from raw state comparisons.
  const epub = useApiQuery(bookEpubQuery(bookId), {
    enabled: convertible,
    ...pollWhileMoving(),
  })

  const generateMut = useApiMutation(generateBookEpub, {
    successToast: "Generating EPUB. Conversion runs first if needed.",
    errorToast: (err: ApiError) => err.message,
  })

  const epubView = artifactView(epub.data)
  return (
    <>
      <VersionRow
        icon="book"
        name={`${title}.${format.toLowerCase()}`}
        meta={`Primary · ${format}`}
        href={`/api/v1/books/${bookId}/file?download=1`}
      />
      {md && (
        <VersionRow
          icon="sparkle"
          name={`${title}.md`}
          meta={[
            "Markdown",
            md.sizeBytes ? formatBytes(md.sizeBytes) : null,
            md.converterVersion ? `converter v${md.converterVersion}` : null,
          ]
            .filter(Boolean)
            .join(" · ")}
          href={`/api/v1/books/${bookId}/markdown/file`}
          // Stale is labelled, never hidden and never auto-invalidated —
          // the audiobook rule (ADR-0025 §2) applied to the rendition.
          // Missing pages are labelled the same way: the conversion went
          // ahead and says what it could not read (ADR-0040).
          note={
            [
              md.stale
                ? "Stale: converted from an older copy of this book."
                : null,
              formatMissingPages(md.missingPages, md.pageCount),
            ]
              .filter(Boolean)
              .join(" ") || undefined
          }
        />
      )}
      {epubView.ready && (
        <VersionRow
          icon="sparkle"
          name={`${title}.epub`}
          meta={[
            "EPUB · generated",
            epub.data?.converterVersion
              ? `converter v${epub.data.converterVersion}`
              : null,
          ]
            .filter(Boolean)
            .join(" · ")}
          href={`/api/v1/books/${bookId}/file?rendition=epub&download=1`}
          note={
            epub.data?.stale
              ? "Stale: generated from an older copy of this book."
              : undefined
          }
        />
      )}
      {convertible && epubView.moving && (
        <p className="t-small">Generating EPUB. This can take a moment…</p>
      )}
      {convertible && epubView.failed && (
        <p
          className="t-small"
          style={{ color: "var(--color-accent-ink)" }}
        >
          EPUB generation failed: {epubView.error ?? "no further detail"}
        </p>
      )}
      {isAdmin && convertible && epubView.canGenerate && (
          <div>
            <Button
              variant="outline"
              size="sm"
              disabled={generateMut.isPending}
              onClick={() => generateMut.mutate(bookId)}
            >
              <Icon name="sparkle" size={13} />{" "}
              {epubView.failed || epubView.stale
                ? "Regenerate EPUB"
                : "Generate EPUB"}
            </Button>
          </div>
        )}
    </>
  )
}

function VersionRow({
  icon,
  name,
  meta,
  href,
  note,
}: {
  icon: "book" | "sparkle"
  name: string
  meta: string
  href: string
  note?: string
}) {
  return (
    <div
      style={{
        display: "flex",
        alignItems: "center",
        gap: 16,
        padding: "10px 12px",
        border: "1px solid var(--color-rule-soft)",
        background: "var(--color-paper-0)",
      }}
    >
      <Icon name={icon} size={16} />
      <div className="grow">
        <div className="t-item-title">{name}</div>
        <div
          className="mono"
          style={{ fontSize: 11, color: "var(--color-ink-3)" }}
        >
          {meta}
        </div>
        {note && (
          <div
            className="t-small"
            style={{ marginTop: 2, color: "var(--color-accent-ink)" }}
          >
            {note}
          </div>
        )}
      </div>
      <Button variant="outline" size="sm" asChild>
        <a href={href} download>
          <Icon name="download" size={13} /> Download
        </a>
      </Button>
    </div>
  )
}
