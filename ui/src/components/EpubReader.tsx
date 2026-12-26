import {
  forwardRef,
  useEffect,
  useImperativeHandle,
  useRef,
  useState,
} from "react"
import ePub from "epubjs"

export type EpubTocEntry = {
  label: string
  href: string
  subitems?: Array<EpubTocEntry>
}

export type EpubProgress = {
  // 0..1, or null while epub.js is still indexing the book and cannot say.
  percent: number | null
  cfi: string
}

export type EpubReaderHandle = {
  next: () => void
  prev: () => void
  goTo: (href: string) => void
}

export type EpubHighlight = {
  cfiRange: string
  color?: string // CSS color (oklch(...) etc.); default is a warm highlight
}

type Props = {
  url: string
  initialCfi?: string
  fontFamily?: string
  fontSize?: number // px
  lineHeight?: number
  highlights?: Array<EpubHighlight>
  onReady?: (meta: { toc: Array<EpubTocEntry>; totalPages: number }) => void
  onProgress?: (p: EpubProgress) => void
  onSelect?: (selection: { cfiRange: string; text: string } | null) => void
  onError?: (err: unknown) => void
}

// EpubReader wraps epub.js and exposes an imperative handle for the
// surrounding chrome (prev/next buttons, TOC click-through) so the route
// can stay declarative. Rendering is paginated ("book-spread") inside a
// fixed-size container — the parent controls layout.
export const EpubReader = forwardRef<EpubReaderHandle, Props>(
  function EpubReaderImpl(
    {
      url,
      initialCfi,
      fontFamily,
      fontSize,
      lineHeight,
      highlights,
      onReady,
      onProgress,
      onSelect,
      onError,
    },
    ref
  ) {
    const containerRef = useRef<HTMLDivElement | null>(null)
    const [booted, setBooted] = useState(false)
    // eslint-disable-next-line @typescript-eslint/no-explicit-any -- epub.js ships no types for this surface
    const renditionRef = useRef<any>(null)

    useEffect(() => {
      if (!containerRef.current) return
      // Mutable flag captured by cleanup. Boxed in an object so
      // TS control-flow analysis doesn't narrow it across the
      // async waits below (otherwise no-unnecessary-condition
      // flags the guards as unreachable).
      const flag = { cancelled: false }
      // eslint-disable-next-line @typescript-eslint/no-explicit-any -- epub.js ships no types for this surface
      let book: any
      // eslint-disable-next-line @typescript-eslint/no-explicit-any -- epub.js ships no types for this surface
      let rendition: any
      let indexed = false
      ;(async () => {
        try {
          // epub.js guesses "directory" mode for URLs without a .epub
          // suffix and starts fetching META-INF/container.xml relative
          // to the parent path. Our /books/:id/file endpoint is a
          // binary zip — explicitly pass openAs: 'epub' so jszip
          // unpacks it in-browser.
          book = ePub(url, { openAs: "epub" })
          if (flag.cancelled) return

          rendition = book.renderTo(containerRef.current, {
            width: "100%",
            height: "100%",
            flow: "paginated",
            allowScriptedContent: true,
          })
          renditionRef.current = rendition

          // Typography overrides applied via themes so they survive page
          // transitions (inline style injection doesn't; epub.js rebuilds
          // the iframe per chapter).
          rendition.themes.default({
            body: {
              "font-family": fontFamily || "Literata Variable, Georgia, serif",
              "font-size": fontSize ? `${fontSize}px` : undefined,
              "line-height": lineHeight ? String(lineHeight) : undefined,
              color: "var(--color-ink-1)",
            },
          })

          // Fire a selection event up the tree whenever the user drags
          // across text inside the iframe. epub.js emits cfiRange + the
          // iframe's `contents` so we can pull the raw string from
          // window.getSelection().
          // eslint-disable-next-line @typescript-eslint/no-explicit-any -- epub.js ships no types for this surface
          rendition.on("selected", (cfiRange: string, contents: any) => {
            let text: string
            try {
              const sel = contents?.window?.getSelection?.()
              text = (sel?.toString() ?? "").trim()
            } catch {
              text = ""
            }
            if (!text) return
            onSelect?.({ cfiRange, text })
          })

          await book.ready
          // Generate per-page locations so percentage_from_cfi works. The
          // 1024-char-per-slice default is the epub.js canonical density —
          // about one page per slice on modern screens.
          // Failing costs the percentage, not the book.
          const indexing: Promise<boolean> = book.locations.generate(1024).then(
            () => true,
            () => false
          )

          await jump(rendition, initialCfi)
          // TS narrows flag.cancelled to false after the earlier guard,
          // even across `await` — but the cleanup mutates it at any
          // await resumption point, so the check still fires at runtime.
          // The condition is not provably unnecessary at runtime — the value comes
          // from an untyped library surface.
          if (flag.cancelled) return

          // Not before the jump has settled: where it first lands is not a
          // place the reader has been.
          // eslint-disable-next-line @typescript-eslint/no-explicit-any -- epub.js ships no types for this surface
          rendition.on("relocated", (location: any) => {
            // No CFI is no place to report.
            const cfi: string | undefined = location?.start?.cfi
            if (!cfi) return
            // Until the book is indexed epub.js answers 0 for everywhere.
            // Passing that on saved 0% over the reader's real progress
            // every time a book was opened.
            onProgress?.({
              cfi,
              percent: indexed ? location.start.percentage : null,
            })
          })

          const toc: Array<EpubTocEntry> =
            book.navigation?.toc?.map(mapToc) ?? []
          onReady?.({ toc, totalPages: book.locations?.total ?? 0 })
          setBooted(true)

          // The percentage is known now, so say where the reader is again.
          indexed = await indexing
          if (indexed && !flag.cancelled) rendition.reportLocation()
        } catch (err) {
          if (!flag.cancelled) onError?.(err)
        }
      })()

      return () => {
        flag.cancelled = true
        try {
          rendition?.destroy()
          book?.destroy()
        } catch {
          // epub.js occasionally throws during teardown on rapid re-mounts;
          // safe to swallow — the container is being detached anyway.
        }
        renditionRef.current = null
      }
      // Intentionally boot once per URL; typography changes flow through
      // the separate effect below so we don't tear down the rendition for
      // a font swap.
      // eslint-disable-next-line react-hooks/exhaustive-deps -- boots once per url; typography flows through a separate effect so a font change does not tear down the rendition
    }, [url, initialCfi])

    // Live typography — re-apply on change without remounting the book.
    useEffect(() => {
      const r = renditionRef.current
      if (!r || !booted) return
      r.themes.default({
        body: {
          "font-family": fontFamily || "Literata Variable, Georgia, serif",
          "font-size": fontSize ? `${fontSize}px` : undefined,
          "line-height": lineHeight ? String(lineHeight) : undefined,
        },
      })
    }, [fontFamily, fontSize, lineHeight, booted])

    // Keep the rendition's highlight overlay in sync with the `highlights`
    // prop. epub.js doesn't expose a bulk setter, so the naive approach —
    // remove everything, re-add — is what we do. At the volumes we care
    // about (dozens per book) this is imperceptible.
    useEffect(() => {
      const r = renditionRef.current
      if (!r || !booted) return
      const applied = new Set<string>()
      const list = highlights ?? []
      for (const h of list) {
        try {
          r.annotations.add("highlight", h.cfiRange, {}, undefined, "hl", {
            fill: h.color ?? "oklch(0.92 0.07 85)",
            "fill-opacity": "0.5",
            "mix-blend-mode": "multiply",
          })
          applied.add(h.cfiRange)
        } catch {
          // Invalid / stale CFI — skip; upstream UI still lists the note.
        }
      }
      return () => {
        for (const cfi of applied) {
          try {
            r.annotations.remove(cfi, "highlight")
          } catch {
            // The rendition may already be torn down; ignore.
          }
        }
      }
    }, [highlights, booted])

    useImperativeHandle(
      ref,
      () => ({
        next: () => renditionRef.current?.next?.(),
        prev: () => renditionRef.current?.prev?.(),
        goTo: (href: string) => {
          const r = renditionRef.current
          // Rejects when the reader closes mid-jump; nothing left to move.
          if (r) jump(r, href).catch(() => undefined)
        },
      }),
      []
    )

    return (
      <div
        ref={containerRef}
        style={{
          width: "100%",
          height: "100%",
          background: "var(--color-paper-0)",
        }}
      />
    )
  }
)

// epub.js measures a chapter before our type and the book's own fonts reach
// it, and jumps by that measure. When the real text runs longer, the target
// has moved on and a resumed book opened pages early. So jump, let the fonts
// arrive, measure again, and jump to where the target ended up.
// eslint-disable-next-line @typescript-eslint/no-explicit-any -- epub.js ships no types for this surface
async function jump(rendition: any, target?: string) {
  await rendition.display(target || undefined)
  if (!target) return
  await Promise.all(
    // eslint-disable-next-line @typescript-eslint/no-explicit-any -- epub.js ships no types for this surface
    rendition.getContents().map(async (contents: any) => {
      await contents.document.fonts.ready
      contents.expand()
    })
  )
  await rendition.display(target)
}

// eslint-disable-next-line @typescript-eslint/no-explicit-any -- epub.js ships no types for this surface
function mapToc(node: any): EpubTocEntry {
  return {
    label: String(node.label ?? "").trim(),
    href: String(node.href ?? ""),
    subitems: Array.isArray(node.subitems)
      ? node.subitems.map(mapToc)
      : undefined,
  }
}
