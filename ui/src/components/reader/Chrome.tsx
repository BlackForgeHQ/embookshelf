import type { ReactNode } from "react"
import { toast } from "sonner"

import type { ReadingPhase } from "@/hooks/useReadingSession"
import type { Locator } from "@/lib/locator"
import { Icon } from "@/components/Icon"
import { Button } from "@/components/ui/button"

/**
 * The chrome the three reader shells share (ADR-0029 §2, slice 2).
 *
 * The split this file draws is lifecycle: the frame around a reader —
 * container, header strip, exit, bookmark, footer, chrome-restore — was
 * spelled two or three times, character-identical but for a background
 * token and the locator a bookmark points at. None of it holds state, a
 * ref or a query, which is exactly why it can be shared when renderer
 * props, imperative handles and restore timing cannot.
 *
 * Nothing here decides *whether* it renders. The shells disagree on that
 * — two gate the header on `chromeVisible` and audio has no such state —
 * and folding those differences in would put the shells' control flow
 * somewhere they cannot see it.
 */

type ReaderContainerProps = {
  /**
   * The page under the reader. The one thing that varies between the
   * three shells: paper-0 for text, paper-2 for comics, paper-1 for
   * audio.
   */
  background: string
  children: ReactNode
}

/**
 * The fullscreen surface a reader lives in. Fixed and above the app
 * chrome, because a reader replaces the page rather than sitting in it.
 */
export function ReaderContainer({
  background,
  children,
}: ReaderContainerProps) {
  return (
    <div
      className="fade-in"
      style={{
        position: "fixed",
        inset: 0,
        background,
        zIndex: 200,
        display: "flex",
        flexDirection: "column",
      }}
    >
      {children}
    </div>
  )
}

/**
 * The reading area's content, or the news that there is none.
 *
 * Every renderer can fail to open a book, and only the text shell used to
 * say so; the others stayed on their loading line. The renderer goes when
 * it has failed, so that line does not sit behind the alert.
 *
 * `opening` is for a renderer with no loading line of its own. The parent
 * must be positioned, and its background is the one shown.
 */
export function OpenedBook({
  phase,
  opening,
  children,
}: {
  phase: ReadingPhase
  opening?: string
  children: ReactNode
}) {
  const failed = phase === "failed"
  const message = failed
    ? "Couldn't open this book."
    : phase === "opening"
      ? opening
      : undefined

  return (
    <>
      {!failed && children}
      {message && (
        <div
          style={{
            position: "absolute",
            inset: 0,
            display: "flex",
            alignItems: "center",
            justifyContent: "center",
            background: "inherit",
          }}
        >
          <span
            className="t-small italic"
            style={{
              color: failed ? "var(--color-accent-ink)" : "var(--color-ink-3)",
            }}
            role={failed ? "alert" : "status"}
          >
            {message}
          </span>
        </div>
      )}
    </>
  )
}

/**
 * Animates the header's space when chrome is hidden. The shells used to
 * unmount the header, which snapped the reading area up by the header's
 * height in one frame. The 1fr→0fr grid collapse animates the space
 * itself; visibility flips after the collapse so hidden controls leave
 * the tab order (see .reader-chrome-collapse in styles.css).
 */
export function CollapsibleChrome({
  visible,
  children,
}: {
  visible: boolean
  children: ReactNode
}) {
  return (
    <div
      className="reader-chrome-collapse"
      data-visible={visible}
      aria-hidden={!visible}
    >
      <div>{children}</div>
    </div>
  )
}

/**
 * The top strip. What sits in it is per-shell — a TOC and type toggle for
 * text, a fit-mode group for comics, a chapter drawer for audio — but the
 * strip itself is the same bar in all three.
 */
export function ReaderHeader({ children }: { children: ReactNode }) {
  return (
    <div
      style={{
        display: "flex",
        alignItems: "center",
        gap: 12,
        padding: "10px 22px",
        borderBottom: "1px solid var(--color-rule-soft)",
        background: "var(--color-paper-1)",
      }}
    >
      {children}
    </div>
  )
}

/**
 * Leaves the reader. Every shell flushes its reading position before
 * navigating rather than relying on the unmount backstop, so the handler
 * stays with the shell that owns the position.
 */

// ReaderShellHeader is the header block three shells used to copy —
// exit, centred title/author·position, the shell's own toggle buttons,
// hide-chrome (#351). The position label is the shell's to word (an
// EPUB has only a percentage, a comic has pages); the frame is not.
// A shell with no title block (audio) omits `title` and gets the
// spacer its hand-rolled header had.
export function ReaderShellHeader({
  onExit,
  title,
  author,
  positionLabel,
  onHideChrome,
  children,
}: {
  onExit: () => void
  title?: string
  author?: string
  positionLabel?: string
  onHideChrome?: () => void
  children?: ReactNode
}) {
  return (
    <ReaderHeader>
      <ExitButton onExit={onExit} />
      {title !== undefined ? (
        <div
          style={{
            flex: 1,
            display: "flex",
            flexDirection: "column",
            alignItems: "center",
          }}
        >
          <div style={{ fontSize: 13, fontWeight: 500, fontStyle: "italic" }}>
            {title}
          </div>
          <div className="t-micro" style={{ fontSize: 10 }}>
            {author}
            {positionLabel ? ` · ${positionLabel}` : ""}
          </div>
        </div>
      ) : (
        <div style={{ flex: 1 }} />
      )}
      {children}
      {onHideChrome && (
        <Button
          variant="ghost"
          size="icon-sm"
          onClick={onHideChrome}
          title="Hide chrome"
          aria-label="Hide chrome"
        >
          <Icon name="close" size={14} />
        </Button>
      )}
    </ReaderHeader>
  )
}

export function ExitButton({ onExit }: { onExit: () => void }) {
  return (
    <Button variant="ghost" size="sm" onClick={onExit}>
      <Icon name="arrow-left" size={14} /> Library
    </Button>
  )
}

type BookmarkButtonProps = {
  /**
   * Where the bookmark points. Each shell names a position in its own
   * currency — a CFI, a page, a time — so the button takes the finished
   * locator rather than trying to derive one.
   *
   * Null means the surface has no position yet: a book opened for the
   * first time whose renderer has not reported, so there is nothing to
   * bookmark.
   */
  locator: Locator | null
  /** True while a bookmark write is in flight. */
  pending: boolean
  onBookmark: (locator: Locator) => void
}

export function BookmarkButton({
  locator,
  pending,
  onBookmark,
}: BookmarkButtonProps) {
  return (
    <Button
      variant="ghost"
      size="icon-sm"
      aria-label="Bookmark"
      disabled={pending}
      onClick={() => {
        if (!locator) {
          toast.info("Open the book first, then bookmark.")
          return
        }
        onBookmark(locator)
      }}
    >
      <Icon name="bookmark" size={14} />
    </Button>
  )
}

type ReaderFooterProps = {
  onPrev: () => void
  onNext: () => void
  /** Where the reader is now — `p.7`, `43%`, or `—` when unknown. */
  leftLabel: string
  /** Where it ends — `p.240`, or the percentage when there is no total. */
  rightLabel: string
  /**
   * The progress bar, between the two labels. It arrives as children
   * because the shells label and seek it differently, and the bar is
   * already its own component (slice 1) — the footer only owns the row.
   */
  children: ReactNode
}

/**
 * The page-turn row: prev, position, bar, total, next.
 *
 * Only the paged shells have one; audio's transport is a different
 * control topology and lives in its own layout.
 */
export function ReaderFooter({
  onPrev,
  onNext,
  leftLabel,
  rightLabel,
  children,
}: ReaderFooterProps) {
  return (
    <div
      style={{
        borderTop: "1px solid var(--color-rule-soft)",
        padding: "10px 22px",
        display: "flex",
        alignItems: "center",
        gap: 14,
        background: "var(--color-paper-1)",
      }}
    >
      <Button variant="ghost" size="sm" onClick={onPrev}>
        <Icon name="chevron-left" size={14} /> Prev
      </Button>
      <div style={{ flex: 1, display: "flex", alignItems: "center", gap: 12 }}>
        <span
          className="mono"
          style={{ fontSize: 10.5, color: "var(--color-ink-3)" }}
        >
          {leftLabel}
        </span>
        {children}
        <span
          className="mono"
          style={{ fontSize: 10.5, color: "var(--color-ink-3)" }}
        >
          {rightLabel}
        </span>
      </div>
      <Button variant="ghost" size="sm" onClick={onNext}>
        Next <Icon name="chevron-right" size={14} />
      </Button>
    </div>
  )
}

/**
 * Brings the header back once chrome is hidden.
 *
 * A fallback, not the primary gesture: the shells also restore from the
 * reading area itself, and they disagree on how — the text shell takes a
 * single click (an EPUB iframe swallows it, so only the letterbox
 * margins respond), the comic shell a double-click, because a single one
 * is already a page turn. That disagreement is why the gesture stays at
 * the call site and only the button is shared.
 */
export function ChromeRestoreButton({ onRestore }: { onRestore: () => void }) {
  return (
    <Button
      variant="outline"
      size="icon-sm"
      onClick={onRestore}
      aria-label="Show reader controls"
      className="absolute top-2 right-2 z-10"
    >
      <Icon name="menu" size={14} />
    </Button>
  )
}
