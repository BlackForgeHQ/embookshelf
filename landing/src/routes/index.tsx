import { createFileRoute } from '@tanstack/react-router'

export const Route = createFileRoute('/')({ component: LandingPage })

type Spine = {
  w: number
  h: number
  bg: string
  color: string
  title: string
  opacity?: number
}

const SHELF_1: Array<Spine> = [
  { w: 28, h: 210, bg: 'var(--color-cov-navy)', color: 'oklch(0.88 0.04 85)', title: 'The Cartographers of Dusk' },
  { w: 22, h: 196, bg: 'var(--color-cov-forest)', color: 'oklch(0.90 0.03 85)', title: 'Instruments' },
  { w: 36, h: 224, bg: 'var(--color-cov-rust)', color: 'oklch(0.92 0.04 85)', title: 'The Pigeon Courier' },
  { w: 24, h: 205, bg: 'var(--color-cov-plum)', color: 'oklch(0.90 0.03 60)', title: 'The Unmade Bed' },
  { w: 30, h: 216, bg: 'var(--color-cov-ochre)', color: 'oklch(0.18 0.02 60)', title: 'Slow Weather' },
  { w: 38, h: 228, bg: 'var(--color-cov-teal)', color: 'oklch(0.90 0.03 180)', title: 'Below the Watermark' },
  { w: 26, h: 208, bg: 'var(--color-cov-olive)', color: 'oklch(0.90 0.03 85)', title: 'A History' },
  { w: 20, h: 192, bg: 'var(--color-cov-brick)', color: 'oklch(0.90 0.04 85)', title: 'Unbound' },
  { w: 32, h: 218, bg: 'var(--color-cov-cream)', color: 'var(--color-ink-1)', title: 'Field Notes' },
  { w: 28, h: 212, bg: 'var(--color-cov-navy)', color: 'oklch(0.88 0.04 85)', title: 'Seventeen Winters', opacity: 0.7 },
]

const SHELF_2: Array<Spine> = [
  { w: 34, h: 198, bg: 'var(--color-cov-forest)', color: 'oklch(0.90 0.03 85)', title: 'The Salt Ledger' },
  { w: 24, h: 205, bg: 'var(--color-cov-rust)', color: 'oklch(0.92 0.04 85)', title: 'Household Gods' },
  { w: 30, h: 212, bg: 'var(--color-cov-plum)', color: 'oklch(0.90 0.03 60)', title: 'Radio Static' },
  { w: 26, h: 196, bg: 'var(--color-cov-teal)', color: 'oklch(0.90 0.03 180)', title: 'Orchard' },
  { w: 22, h: 200, bg: 'var(--color-cov-olive)', color: 'oklch(0.90 0.03 85)', title: 'Tidewater' },
  { w: 36, h: 220, bg: 'var(--color-cov-ochre)', color: 'oklch(0.18 0.02 60)', title: 'Almanac for the Sleepless' },
  { w: 28, h: 208, bg: 'var(--color-cov-brick)', color: 'oklch(0.90 0.04 85)', title: 'The Glass Apiary' },
  { w: 32, h: 214, bg: 'var(--color-cov-navy)', color: 'oklch(0.88 0.04 85)', title: 'Letters' },
]

function Shelf({ spines }: { spines: Array<Spine> }) {
  return (
    <div className="shelf">
      <div className="shelf-books">
        {spines.map((s, i) => (
          <div
            key={i}
            className="spine"
            style={{
              width: `${s.w}px`,
              height: `${s.h}px`,
              background: s.bg,
              color: s.color,
              ...(s.opacity !== undefined ? { opacity: s.opacity } : null),
            }}
          >
            <span className="spine-title">{s.title}</span>
          </div>
        ))}
      </div>
      <div className="shelf-plank" />
    </div>
  )
}

const CheckIcon = () => (
  <svg
    width="15"
    height="15"
    viewBox="0 0 24 24"
    fill="none"
    stroke="var(--color-editorial-accent)"
    strokeWidth="2"
    strokeLinecap="round"
    strokeLinejoin="round"
  >
    <path d="M4 12l5 5L20 6" />
  </svg>
)

const GitHubIcon = () => (
  <svg
    width="15"
    height="15"
    viewBox="0 0 24 24"
    fill="none"
    stroke="currentColor"
    strokeWidth="1.5"
    strokeLinecap="round"
    strokeLinejoin="round"
  >
    <path d="M9 19c-5 1.5-5-2.5-7-3m14 6v-3.87a3.37 3.37 0 00-.94-2.61c3.14-.35 6.44-1.54 6.44-7A5.44 5.44 0 0020 4.77 5.07 5.07 0 0019.91 1S18.73.65 16 2.48a13.38 13.38 0 00-7 0C6.27.65 5.09 1 5.09 1A5.07 5.07 0 005 4.77a5.44 5.44 0 00-1.5 3.78c0 5.42 3.3 6.61 6.44 7A3.37 3.37 0 009 18.13V22" />
  </svg>
)

type EnvVar = { name: string; def: string; note: string }

const ENV_SERVER: Array<EnvVar> = [
  {
    name: 'DATABASE_URL',
    def: 'postgres://localhost:5432/embookshelf',
    note: 'Postgres is required (ADR-0023). A sqlite:// DSN refuses to boot and points at import-sqlite.',
  },
  { name: 'APP_URL', def: 'request origin', note: 'Public origin. Feeds the OIDC redirect URI and the email links.' },
  {
    name: 'EMBOOKSHELF_SECRET_KEY',
    def: 'unset — dev only',
    note: 'Base64 32 bytes. AES-256-GCM for provider keys, OIDC secrets, the LLM key and TTS keys at rest.',
  },
  { name: 'EMBOOKSHELF_PORT', def: '6060', note: 'HTTP listen port.' },
  { name: 'ALLOWED_ORIGINS', def: '*', note: 'CORS / CSRF allow-list checked against Origin and Referer.' },
  { name: 'MIGRATE_ON_START', def: 'true', note: 'Apply the app schema and the River job-queue migrations on boot.' },
  { name: 'BOOKDROP_PATH', def: './bookdrop', note: 'Watched folder — the only ingest path (ADR-0018).' },
  { name: 'DATA_PATH', def: './data', note: 'Covers and on-disk caches.' },
]

const ENV_S3: Array<EnvVar> = [
  { name: 'EMBOOKSHELF_S3_BUCKET', def: 'unset', note: 'Shared bucket. Empty disables creating kind=s3 libraries.' },
  { name: 'EMBOOKSHELF_S3_ENDPOINT', def: 'unset', note: 'Custom endpoint for MinIO, R2, B2, Wasabi. Scheme optional.' },
  {
    name: 'EMBOOKSHELF_S3_FORCE_PATH_STYLE',
    def: 'false',
    note: 'Path-style addressing — required by MinIO and some R2 setups.',
  },
  {
    name: 'EMBOOKSHELF_S3_BOOKDROP_PREFIX',
    def: 'unset',
    note: 'S3 drop zone: objects under this prefix are staged into BookDrop, then deleted from the bucket.',
  },
  { name: 'EMBOOKSHELF_PRESIGN_TTL', def: '10m', note: 'Presigned URL lifetime for S3-backed downloads.' },
  {
    name: 'EMBOOKSHELF_PRESIGN_FALLBACK',
    def: 'stream',
    note: 'Set to presign for 302 redirects. Presign needs bucket-side CORS for the app origin.',
  },
  {
    name: 'EMBOOKSHELF_S3_RENAME_GRACE',
    def: 'max(2 × TTL, 1h)',
    note: 'Delay before the orphan sweeper deletes old keys after an edit-time rename (ADR-0005).',
  },
]

const ENV_OTEL: Array<EnvVar> = [
  { name: 'OTEL_ENABLED', def: 'false', note: 'Server traces, metrics and logs over OTLP. Off means no telemetry leaves the box.' },
  { name: 'OTEL_EXPORTER_OTLP_ENDPOINT', def: 'unset', note: 'Collector address: host:port for grpc (the default), a base URL when OTEL_EXPORTER_OTLP_PROTOCOL is http/protobuf.' },
  { name: 'NEXT_PUBLIC_OTEL_ENABLED', def: 'false', note: 'Browser SDK opt-in. Build-time, so it only applies to a UI you build yourself.' },
]

function EnvTable({ title, vars }: { title: string; vars: Array<EnvVar> }) {
  return (
    <div className="env-group">
      <div className="env-group-title mono">{title}</div>
      <div className="env-table">
        {vars.map((v) => (
          <div className="env-row" key={v.name}>
            <div className="env-var mono">{v.name}</div>
            <div className="env-default mono">{v.def}</div>
            <div className="env-note">{v.note}</div>
          </div>
        ))}
      </div>
    </div>
  )
}

function LandingPage() {
  return (
    <>
      {/* HERO */}
      <section className="hero">
        <div className="hero-inner">
          <div>
            <div className="hero-eyebrow">Self-hosted · Open source · AGPL-3.0</div>
            <h1 className="hero-headline">
              Books you own,<br />shelved <em>your way.</em>
            </h1>
            <p className="hero-sub">
              A private library for every book you own. EPUB, PDF, comics and
              audiobooks — organised, readable, and fully yours. Optional AI
              reading guides and narration that can run entirely on your own
              hardware. No cloud account. No subscription.
            </p>
            <div className="hero-actions">
              <a href="https://github.com/BlackForgeHQ/embookshelf" className="btn-hero">
                <GitHubIcon />
                View on GitHub
              </a>
              <a href="#run" className="btn-ghost">
                <svg
                  width="15"
                  height="15"
                  viewBox="0 0 24 24"
                  fill="none"
                  stroke="currentColor"
                  strokeWidth="1.5"
                  strokeLinecap="round"
                  strokeLinejoin="round"
                >
                  <path d="M21 15v4a2 2 0 01-2 2H5a2 2 0 01-2-2v-4M7 10l5 5 5-5M12 15V3" />
                </svg>
                Run it in five minutes
              </a>
            </div>
            <p className="hero-note mono">
              One container + Postgres · OPDS 1.2 · MCP · reMarkable · send-to-Kindle
            </p>
          </div>

          <div className="hero-visual">
            <Shelf spines={SHELF_1} />
            <Shelf spines={SHELF_2} />
          </div>
        </div>
      </section>

      {/* STATS */}
      <div className="stats-wrap">
        <div className="stats-wrap-inner">
          <div className="stats-row">
            <div className="stat-item">
              <div className="stat-num">4</div>
              <div className="stat-label">Built-in readers</div>
              <div className="stat-sub">EPUB, PDF, comics, audiobook</div>
            </div>
            <div className="stat-item">
              <div className="stat-num">6</div>
              <div className="stat-label">Metadata providers</div>
              <div className="stat-sub">Google Books, Open Library, Hardcover, Goodreads, Amazon, DuckDuckGo</div>
            </div>
            <div className="stat-item">
              <div className="stat-num">3</div>
              <div className="stat-label">Auth methods</div>
              <div className="stat-sub">Local sessions, OIDC / SSO, reverse-proxy headers</div>
            </div>
            <div className="stat-item">
              <div className="stat-num">
                1<span>×</span>
              </div>
              <div className="stat-label">Container</div>
              <div className="stat-sub">Single image plus Postgres — nothing else required</div>
            </div>
          </div>
        </div>
      </div>

      {/* FEATURES */}
      <section className="section" id="features">
        <div className="section-inner">
          <div className="section-label">Features</div>
          <h2 className="section-h2">Everything a reading library should be.</h2>
          <p className="section-sub">
            Not a sync service you tolerate. A home you actually want to use.
          </p>

          <div className="features-grid">
            <div className="feature-card">
              <svg
                className="feature-icon"
                viewBox="0 0 24 24"
                fill="none"
                stroke="currentColor"
                strokeWidth="1.5"
                strokeLinecap="round"
                strokeLinejoin="round"
              >
                <path d="M4 19.5A2.5 2.5 0 016.5 17H20" />
                <path d="M6.5 2H20v20H6.5A2.5 2.5 0 014 19.5v-15A2.5 2.5 0 016.5 2z" />
              </svg>
              <div className="feature-h3">Built-in readers</div>
              <p className="feature-p">
                EPUB, PDF, comic and audiobook readers, all in the browser. One
                resume token per book covers every format — CFI for EPUB, page
                for PDF, timestamp for audio — so you pick up where you left off
                whichever way you were consuming it.
              </p>
            </div>

            <div className="feature-card">
              <svg
                className="feature-icon"
                viewBox="0 0 24 24"
                fill="none"
                stroke="currentColor"
                strokeWidth="1.5"
                strokeLinecap="round"
                strokeLinejoin="round"
              >
                <path d="M21 21l-6-6m2-5a7 7 0 11-14 0 7 7 0 0114 0z" />
              </svg>
              <div className="feature-h3">Metadata, six providers</div>
              <p className="feature-p">
                Covers, descriptions, series and ratings streamed in over SSE as
                each provider answers. Per-field padlocks keep automation off the
                fields you curated by hand, and every edit is written back to a
                JSON sidecar and a Calibre-compatible OPF.
              </p>
            </div>

            <div className="feature-card">
              <svg
                className="feature-icon"
                viewBox="0 0 24 24"
                fill="none"
                stroke="currentColor"
                strokeWidth="1.5"
                strokeLinecap="round"
                strokeLinejoin="round"
              >
                <path d="M13 10V3L4 14h7v7l9-11h-7z" />
              </svg>
              <div className="feature-h3">Smart shelves</div>
              <p className="feature-p">
                Rule-based shelves that populate themselves — "essays rated 4★+",
                "unread, published since 2020" — alongside hand-curated ones. Both
                get an accent colour and an icon.
              </p>
            </div>

            <div className="feature-card">
              <svg
                className="feature-icon"
                viewBox="0 0 24 24"
                fill="none"
                stroke="currentColor"
                strokeWidth="1.5"
                strokeLinecap="round"
                strokeLinejoin="round"
              >
                <rect x="4" y="3" width="16" height="18" rx="2" />
                <path d="M4 9h16M10 3v6" />
              </svg>
              <div className="feature-h3">BookDrop ingest</div>
              <p className="feature-p">
                Watch a folder, drag files onto the page, or point it at an S3
                prefix. embookshelf extracts metadata and a cover, then queues
                the file for your approval before anything enters the library.
              </p>
            </div>

            <div className="feature-card">
              <svg
                className="feature-icon"
                viewBox="0 0 24 24"
                fill="none"
                stroke="currentColor"
                strokeWidth="1.5"
                strokeLinecap="round"
                strokeLinejoin="round"
              >
                <path d="M12 3l1.9 4.6L18.5 9l-4.6 1.9L12 15.5l-1.9-4.6L5.5 9l4.6-1.4z" />
                <path d="M18 15l.9 2.1L21 18l-2.1.9L18 21l-.9-2.1L15 18l2.1-.9z" />
              </svg>
              <div className="feature-h3">Reading guides</div>
              <p className="feature-p">
                An LLM-written orientation per book: what it is about, who it
                suits, who should skip it. Any OpenAI-compatible endpoint works,
                so a local Ollama keeps every book on your own hardware. Off by
                default; generation is always a button someone presses.
              </p>
            </div>

            <div className="feature-card">
              <svg
                className="feature-icon"
                viewBox="0 0 24 24"
                fill="none"
                stroke="currentColor"
                strokeWidth="1.5"
                strokeLinecap="round"
                strokeLinejoin="round"
              >
                <path d="M12 2a3 3 0 013 3v6a3 3 0 01-6 0V5a3 3 0 013-3z" />
                <path d="M19 10a7 7 0 01-14 0M12 17v4" />
              </svg>
              <div className="feature-h3">Audiobook narration</div>
              <p className="feature-p">
                Read an EPUB aloud and save it beside the book as an MP3 with
                chapter marks. OpenAI-compatible, ElevenLabs or Azure Speech —
                or a local Kokoro for free. Admin-only, one book at a time,
                priced in front of you before the run starts.
              </p>
            </div>

            <div className="feature-card">
              <svg
                className="feature-icon"
                viewBox="0 0 24 24"
                fill="none"
                stroke="currentColor"
                strokeWidth="1.5"
                strokeLinecap="round"
                strokeLinejoin="round"
              >
                <path d="M14 2H6a2 2 0 00-2 2v16a2 2 0 002 2h12a2 2 0 002-2V8z" />
                <path d="M14 2v6h6M9 13h6M9 17h4" />
              </svg>
              <div className="feature-h3">Converter extension</div>
              <p className="feature-p">
                An optional sidecar image that turns a PDF into Markdown, and from
                there into an EPUB. The PDF's bookmarks become the chapters, and
                pages with no readable text are listed on the book instead of
                going missing quietly. Everything else works without it.
              </p>
            </div>

            <div className="feature-card">
              <svg
                className="feature-icon"
                viewBox="0 0 24 24"
                fill="none"
                stroke="currentColor"
                strokeWidth="1.5"
                strokeLinecap="round"
                strokeLinejoin="round"
              >
                <path d="M17 21v-2a4 4 0 00-4-4H5a4 4 0 00-4 4v2" />
                <circle cx="9" cy="7" r="4" />
                <path d="M23 21v-2a4 4 0 00-3-3.87M16 3.13a4 4 0 010 7.75" />
              </svg>
              <div className="feature-h3">Multi-user &amp; SSO</div>
              <p className="feature-p">
                Per-user shelves, progress, annotations and preferences. OIDC for
                Google, GitHub or your own IdP with PKCE on every flow, plus
                forward auth for Authelia, oauth2-proxy, Traefik and Cloudflare
                Access. Admin invites and password reset ride the SMTP transport.
              </p>
            </div>

            <div className="feature-card">
              <svg
                className="feature-icon"
                viewBox="0 0 24 24"
                fill="none"
                stroke="currentColor"
                strokeWidth="1.5"
                strokeLinecap="round"
                strokeLinejoin="round"
              >
                <ellipse cx="12" cy="6" rx="8" ry="3" />
                <path d="M4 6v6c0 1.7 3.6 3 8 3s8-1.3 8-3V6M4 12v6c0 1.7 3.6 3 8 3s8-1.3 8-3v-6" />
              </svg>
              <div className="feature-h3">Local disk or S3</div>
              <p className="feature-p">
                Every byte of every book flows through one storage seam. A
                library is backed by the filesystem or by S3 — MinIO, R2, B2,
                AWS — with presigned delivery, and edit-time renames copy first
                so links issued a minute ago still resolve.
              </p>
            </div>

            <div className="feature-card">
              <svg
                className="feature-icon"
                viewBox="0 0 24 24"
                fill="none"
                stroke="currentColor"
                strokeWidth="1.5"
                strokeLinecap="round"
                strokeLinejoin="round"
              >
                <path d="M21 15a2 2 0 01-2 2H7l-4 4V5a2 2 0 012-2h14a2 2 0 012 2z" />
                <path d="M8 8h8M8 12h5" />
              </svg>
              <div className="feature-h3">Your library in your assistant</div>
              <p className="feature-p">
                A built-in MCP server lets Claude, Cursor and other assistants
                search your library, read a book's text and look up your
                highlights. Read-only, off until an admin turns it on, and each
                person's token sees only what they can.
              </p>
            </div>

            <div className="feature-card">
              <svg
                className="feature-icon"
                viewBox="0 0 24 24"
                fill="none"
                stroke="currentColor"
                strokeWidth="1.5"
                strokeLinecap="round"
                strokeLinejoin="round"
              >
                <path d="M12 20h9" />
                <path d="M16.5 3.5a2.1 2.1 0 013 3L7 19l-4 1 1-4z" />
              </svg>
              <div className="feature-h3">Highlights &amp; stats</div>
              <p className="feature-p">
                Highlight a passage, leave a note in the margin, and find them all
                again in the Notebook. Reading sessions add up to a heatmap of
                when and how much you read — or switch recording off.
              </p>
            </div>

            <div className="feature-card">
              <svg
                className="feature-icon"
                viewBox="0 0 24 24"
                fill="none"
                stroke="currentColor"
                strokeWidth="1.5"
                strokeLinecap="round"
                strokeLinejoin="round"
              >
                <path d="M12 2l9 5v10l-9 5-9-5V7z" />
                <path d="M3 7l9 5 9-5M12 12v10" />
              </svg>
              <div className="feature-h3">Compose or Kubernetes</div>
              <p className="feature-p">
                One compose file for a home server, or a Helm chart published with
                every release. The chart runs the app and the converter together,
                in versions released to match.
              </p>
            </div>
          </div>
        </div>
      </section>

      {/* FORMAT SUPPORT */}
      <section className="section section-alt" id="formats">
        <div className="section-inner">
          <div className="two-col">
            <div>
              <div className="section-label">Format support</div>
              <h2 className="section-h2">
                Every format<br />you actually have.
              </h2>
              <p className="section-sub">
                Most digital libraries are EPUB-centric. embookshelf ingests nine
                file types — metadata, cover and all — and reads four of them in
                the browser with a dedicated reader each. The rest download and
                serve over OPDS.
              </p>
              <div className="ornament">
                <div className="ornament-line" />
                <div className="ornament-glyph">· · ·</div>
                <div className="ornament-line" />
              </div>
            </div>
            <div>
              <div className="format-list">
                <div className="format-item">
                  <span className="format-badge epub">EPUB</span>
                  <span className="format-name">EPUB 2 &amp; 3</span>
                  <span className="format-note">Paginated · TOC · CFI resume</span>
                </div>
                <div className="format-item">
                  <span className="format-badge pdf">PDF</span>
                  <span className="format-name">PDF</span>
                  <span className="format-note">pdf.js · → Markdown &amp; EPUB</span>
                </div>
                <div className="format-item">
                  <span className="format-badge cbz">CBZ</span>
                  <span className="format-name">CBZ · CBR · CB7</span>
                  <span className="format-note">ComicInfo.xml · manga mode</span>
                </div>
                <div className="format-item">
                  <span className="format-badge audio">M4B</span>
                  <span className="format-name">MP3 · M4A · M4B</span>
                  <span className="format-note">Chapter nav · range requests</span>
                </div>
                <div className="format-item">
                  <span className="format-badge">MOBI</span>
                  <span className="format-name">MOBI · AZW3 · FB2</span>
                  <span className="format-note">Metadata + cover · download / OPDS</span>
                </div>
              </div>
            </div>
          </div>
        </div>
      </section>

      {/* READING EXPERIENCE */}
      <section className="section">
        <div className="section-inner">
          <div className="two-col reverse">
            <div>
              <div className="section-label">Reader</div>
              <h2 className="section-h2">A reading experience that respects the text.</h2>
              <p className="section-sub">
                The embookshelf reader uses Literata — commissioned for Google
                Play Books — as its default reading face. Theme, font, size and
                line height are saved per user.
              </p>
              <ul className="reader-checklist">
                <li>
                  <CheckIcon />
                  Light, sepia and dark themes, one page or two
                </li>
                <li>
                  <CheckIcon />
                  Table of contents, bookmarks, highlights, margin notes
                </li>
                <li>
                  <CheckIcon />
                  Hide the toolbar when you want just the page
                </li>
                <li>
                  <CheckIcon />
                  Reading sessions feed a stats heatmap, live over SSE
                </li>
                <li>
                  <CheckIcon />
                  A narrated EPUB gets a Read / Listen switch, same book
                </li>
              </ul>
            </div>

            <div>
              <div className="screen-mockup">
                <div className="mockup-titlebar">
                  <div className="mockup-dot" style={{ background: 'oklch(0.68 0.15 25)' }} />
                  <div className="mockup-dot" style={{ background: 'oklch(0.75 0.12 80)' }} />
                  <div className="mockup-dot" style={{ background: 'oklch(0.62 0.15 140)' }} />
                  <div className="mockup-url">embookshelf.local/read/b1</div>
                </div>
                <div className="reader-body">
                  <div className="reader-chapter-label">Chapter Seven</div>
                  <div className="reader-chapter-title">The Mapmaker's Return</div>
                  <p className="reader-p">
                    <span className="reader-dropcap">T</span>
                    he village had not been on any of her grandfather's maps.
                    Ellen could not at first decide whether this was because he
                    had missed it, or because it had not yet existed when he
                    last passed through.
                  </p>
                  <p className="reader-p indent">
                    She walked down what she took to be the main street, pulling
                    her coat around her. It was not yet evening but the light
                    had already begun to fail in the way it did only this far
                    north.
                  </p>
                  <p className="reader-p indent last">
                    "You'll be the one looking for the house," a woman said from
                    behind her.
                  </p>
                </div>
                <div className="reader-foot">
                  <span className="reader-foot-label">p.138</span>
                  <div className="reader-progress">
                    <div className="reader-progress-bar" />
                  </div>
                  <span className="reader-foot-label">33%</span>
                </div>
              </div>
            </div>
          </div>
        </div>
      </section>

      {/* AI, ON YOUR TERMS */}
      <section className="section section-alt" id="ai">
        <div className="section-inner">
          <div className="two-col">
            <div>
              <div className="section-label">AI features</div>
              <h2 className="section-h2">
                Optional AI,<br />on your own hardware.
              </h2>
              <p className="section-sub">
                Reading guides, narration, PDF conversion and the MCP server are
                all off by default and all configured in the admin UI — not by
                env var — so credentials are encrypted at rest and change without
                a restart. Point guides and narration at a local model and your
                books never leave your machine.
              </p>
              <div className="deploy-note" style={{ marginTop: '24px' }}>
                <svg
                  width="16"
                  height="16"
                  viewBox="0 0 24 24"
                  fill="none"
                  stroke="var(--color-editorial-accent)"
                  strokeWidth="1.5"
                  strokeLinecap="round"
                  strokeLinejoin="round"
                >
                  <circle cx="12" cy="12" r="10" />
                  <path d="M12 16v-4M12 8h.01" />
                </svg>
                <span>
                  Reading guides and audiobooks have a{' '}
                  <strong>Test connection</strong> button that spends one short
                  request, so a wrong key surfaces now rather than forty minutes
                  into a run.
                </span>
              </div>
            </div>
            <div>
              <div className="ai-list">
                <div className="ai-item">
                  <div className="ai-head">
                    <span className="ai-name">Reading guides</span>
                    <span className="ai-tag mono">Settings → Reading guides</span>
                  </div>
                  <p className="ai-desc">
                    Base URL, model, credential, guide language, and how much book
                    text to send. Any OpenAI-compatible endpoint — Ollama, vLLM,
                    OpenAI, whatever answers the shape. Run it per book, or as an
                    admin run over the library that shows a token estimate first.
                  </p>
                </div>
                <div className="ai-item">
                  <div className="ai-head">
                    <span className="ai-name">Audiobook narration</span>
                    <span className="ai-tag mono">Settings → Audiobooks</span>
                  </div>
                  <p className="ai-desc">
                    One engine — OpenAI-compatible, ElevenLabs or Azure Speech —
                    with a key, a model and a voice. <em>Load voices</em> lists
                    what the engine really offers. EPUB only; the MP3 lands beside
                    the book with chapter marks a podcast player can read.
                  </p>
                </div>
                <div className="ai-item">
                  <div className="ai-head">
                    <span className="ai-name">Converter sidecar</span>
                    <span className="ai-tag mono">Settings → Converter</span>
                  </div>
                  <p className="ai-desc">
                    A separate image on the compose-internal network. Point the
                    panel at <code>http://converter:6070</code> and a PDF gains a
                    Markdown rendition — which is what guides and assistants read
                    — plus an optional generated EPUB. Only a PDF with no text on
                    any page, such as a scan, is refused.
                  </p>
                </div>
                <div className="ai-item">
                  <div className="ai-head">
                    <span className="ai-name">MCP server</span>
                    <span className="ai-tag mono">Settings → MCP</span>
                  </div>
                  <p className="ai-desc">
                    Served at <code>/mcp</code> by the same binary. Create a token
                    under <em>Account → MCP access</em> and paste the ready-made
                    setup into Claude Code, Claude Desktop, Cursor or another MCP
                    client. What an assistant reads goes to the model behind it,
                    so choose one you trust with your books.
                  </p>
                </div>
              </div>
            </div>
          </div>
        </div>
      </section>

      {/* DEPLOY */}
      <section className="section" id="deploy">
        <div className="section-inner">
          <div className="two-col">
            <div>
              <div className="section-label">Deploy</div>
              <h2 className="section-h2">
                One image,<br />one database.
              </h2>
              <p className="section-sub">
                The UI is embedded in the Go binary — no Node runtime in
                production. Postgres is the only external dependency, and the
                bundled compose file brings its own. Nothing phones home unless
                you turn OpenTelemetry on.
              </p>
              <div className="sync-list" style={{ marginTop: '28px' }}>
                <div className="sync-item">
                  <span className="sync-dot" style={{ background: 'oklch(0.58 0.12 140)' }} />
                  <div>
                    <div className="sync-name">Docker Compose</div>
                    <div className="sync-desc">Recommended · app + Postgres, behind your proxy</div>
                  </div>
                </div>
                <div className="sync-item">
                  <span className="sync-dot" style={{ background: 'var(--color-editorial-accent)' }} />
                  <div>
                    <div className="sync-name">Kubernetes</div>
                    <div className="sync-desc">Helm chart · app + converter</div>
                  </div>
                </div>
                <div className="sync-item">
                  <span className="sync-dot" style={{ background: 'oklch(0.58 0.015 250)' }} />
                  <div>
                    <div className="sync-name">Existing Postgres</div>
                    <div className="sync-desc">docker run with DATABASE_URL</div>
                  </div>
                </div>
                <div className="sync-item">
                  <span className="sync-dot" style={{ background: 'var(--color-ink-4)' }} />
                  <div>
                    <div className="sync-name">Single binary</div>
                    <div className="sync-desc">make build → ./tmp/embookshelf</div>
                  </div>
                </div>
              </div>
            </div>

            <div>
              <div className="deploy-block">
                <div className="deploy-label">compose.prod.yml (excerpt)</div>
                <pre className="deploy-code">
                  <span className="comment"># The whole stack: app + Postgres</span>
                  {'\n'}services:{'\n'}  embookshelf:{'\n'}    image: <span className="accent">ghcr.io/blackforgehq/embookshelf:latest</span>
                  {'\n'}    ports: ["<span className="green">127.0.0.1:6060</span>:6060"]{'\n'}    environment:{'\n'}      DATABASE_URL: <span className="green">postgres://…:5432/embookshelf</span>
                  {'\n'}      APP_URL: <span className="green">https://books.example.com</span>
                  {'\n'}      EMBOOKSHELF_SECRET_KEY: <span className="green">${'{'}EMBOOKSHELF_SECRET_KEY{'}'}</span>
                  {'\n'}    volumes:{'\n'}      - <span className="accent">embookshelf_data:/data</span>
                  {'\n'}      - <span className="accent">embookshelf_bookdrop:/bookdrop</span>
                  {'\n\n'}  postgres-embookshelf:{'\n'}    image: <span className="accent">postgres:16-alpine</span>
                  {'\n\n'}<span className="comment"># docker compose -f compose.prod.yml up -d</span>
                </pre>
              </div>
              <div className="deploy-note">
                <svg
                  width="16"
                  height="16"
                  viewBox="0 0 24 24"
                  fill="none"
                  stroke="var(--color-editorial-accent)"
                  strokeWidth="1.5"
                  strokeLinecap="round"
                  strokeLinejoin="round"
                >
                  <circle cx="12" cy="12" r="10" />
                  <path d="M12 8v4l3 3" />
                </svg>
                <span>
                  The app image is distroless/nonroot (uid 65532) and binds to
                  loopback, so your reverse proxy is the only thing exposed.
                </span>
              </div>
            </div>
          </div>
        </div>
      </section>

      {/* RUN IT */}
      <section className="section section-alt" id="run">
        <div className="section-inner">
          <div className="section-label">Run it</div>
          <h2 className="section-h2">From nothing to a shelf, in four steps.</h2>
          <p className="section-sub">
            Clone the repo for the compose file, or lift the excerpt above into
            your own stack. Schema migrations apply on boot.
          </p>

          <div className="run-cols">
            <div>
              <div className="run-heading mono">Production</div>
              <ol className="steps">
                <li className="step">
                  <span className="step-num mono">1</span>
                  <div className="step-body">
                    <div className="step-title">Create a .env next to the compose file</div>
                    <pre className="step-code mono">{`cat > .env <<EOF
POSTGRES_PASSWORD=$(openssl rand -hex 24)
APP_URL=https://books.example.com
SESSION_SECRET=$(openssl rand -hex 32)
EMBOOKSHELF_SECRET_KEY=$(openssl rand -base64 32)
EOF`}</pre>
                    <div className="step-note">
                      Run this in a shell, with your own <code>APP_URL</code>. All
                      four are required — the compose file refuses to start
                      without them. Keep <code>EMBOOKSHELF_SECRET_KEY</code>: it
                      decrypts every stored credential, and it belongs in your
                      backups alongside the database.
                    </div>
                  </div>
                </li>
                <li className="step">
                  <span className="step-num mono">2</span>
                  <div className="step-body">
                    <div className="step-title">Bring the stack up</div>
                    <pre className="step-code mono">{`docker compose -f compose.prod.yml up -d`}</pre>
                    <div className="step-note">
                      Add <code>--profile converter</code> to also start the
                      PDF-to-Markdown sidecar, then point{' '}
                      <strong>Settings → Converter</strong> at{' '}
                      <code>http://converter:6070</code>.
                    </div>
                  </div>
                </li>
                <li className="step">
                  <span className="step-num mono">3</span>
                  <div className="step-body">
                    <div className="step-title">Open the app and claim the admin account</div>
                    <div className="step-note">
                      First signup at your <code>APP_URL</code> becomes the
                      admin. Then create a library in{' '}
                      <strong>Settings → Libraries</strong> — one root per
                      library, fixed at creation, local disk or S3.
                    </div>
                  </div>
                </li>
                <li className="step">
                  <span className="step-num mono">4</span>
                  <div className="step-body">
                    <div className="step-title">Drop books in</div>
                    <div className="step-note">
                      Copy files into the bookdrop volume, drag them onto the
                      BookDrop page, or write them to an S3 prefix. They surface
                      for review; approving moves the file into the library.
                    </div>
                  </div>
                </li>
              </ol>
            </div>

            <div>
              <div className="run-heading mono">Development</div>
              <ol className="steps">
                <li className="step">
                  <span className="step-num mono">1</span>
                  <div className="step-body">
                    <div className="step-title">Prerequisites</div>
                    <div className="step-note">Go 1.26, Bun 1.5+, Docker.</div>
                  </div>
                </li>
                <li className="step">
                  <span className="step-num mono">2</span>
                  <div className="step-body">
                    <div className="step-title">One-time setup</div>
                    <pre className="step-code mono">{`make db-up        # start Postgres
make ui-install   # bun install in ui/
make converter-up # optional sidecar on :6070`}</pre>
                  </div>
                </li>
                <li className="step">
                  <span className="step-num mono">3</span>
                  <div className="step-body">
                    <div className="step-title">Iterate</div>
                    <pre className="step-code mono">{`make up   # Go on :6060 + Next.js on :5173`}</pre>
                    <div className="step-note">
                      Open <code>http://localhost:5173</code>. Next.js forwards{' '}
                      <code>/api</code>, <code>/opds</code> and{' '}
                      <code>/events</code> to the Go server, so cookies and SSE
                      keep flowing. <code>make seed</code> gives you{' '}
                      <code>admin@local / changeme</code>.
                    </div>
                  </div>
                </li>
                <li className="step">
                  <span className="step-num mono">4</span>
                  <div className="step-body">
                    <div className="step-title">Build the single binary</div>
                    <pre className="step-code mono">{`make build && ./tmp/embookshelf`}</pre>
                    <div className="step-note">
                      The SPA is compiled into <code>internal/staticfs/dist</code>{' '}
                      and embedded — the result ships without Node or Bun.
                    </div>
                  </div>
                </li>
              </ol>
            </div>
          </div>

          <div className="callout">
            <div className="callout-title">Running Kubernetes?</div>
            <p className="callout-body">
              Install the Helm chart instead. Bring your own ingress and Postgres:
            </p>
            <pre className="step-code mono">{`kubectl create secret generic embookshelf \\
  --from-literal=EMBOOKSHELF_SECRET_KEY=$(openssl rand -base64 32)

helm install embookshelf oci://ghcr.io/blackforgehq/charts/embookshelf \\
  --set appUrl=https://books.example.com`}</pre>
            <p className="callout-body">
              The database URL comes from the <code>uri</code> key of a Secret
              named <code>embookshelf-db-app</code>, which is what CloudNativePG
              creates for a cluster called <code>embookshelf-db</code>. Point{' '}
              <code>database.secretName</code> at another Secret if yours differs.
            </p>
          </div>

          <div className="callout">
            <div className="callout-title">Coming from a SQLite install?</div>
            <p className="callout-body">
              embookshelf is Postgres-only and refuses to boot on a{' '}
              <code>sqlite://</code> DSN. Migrate in one command, into an empty
              database:
            </p>
            <pre className="step-code mono">{`DATABASE_URL='postgres://user:pass@host:5432/embookshelf' \\
  embookshelf import-sqlite --from ./data/embookshelf.db`}</pre>
            <p className="callout-body">
              Queued background jobs don't transfer — trigger a library scan
              afterwards.
            </p>
          </div>
        </div>
      </section>

      {/* CONFIGURATION */}
      <section className="section" id="config">
        <div className="section-inner">
          <div className="section-label">Configuration</div>
          <h2 className="section-h2">Env for the machine. UI for everything else.</h2>
          <p className="section-sub">
            Metadata providers, OIDC, SMTP, reading guides, audiobooks, the
            converter and MCP are configured in the admin UI and stored in{' '}
            <code>app_settings</code> — changeable without a restart, encrypted
            at rest. The env vars below are the ones the process needs before it
            can serve a request. All are optional unless noted.
          </p>

          <EnvTable title="Server / database" vars={ENV_SERVER} />
          <EnvTable title="S3 storage — only for kind=s3 libraries" vars={ENV_S3} />
          <EnvTable title="OpenTelemetry — off unless you ask for it" vars={ENV_OTEL} />

          <div className="callout">
            <div className="callout-title">What changed recently</div>
            <ul className="callout-list">
              <li>
                <strong>MCP server.</strong> Assistants can search and read your
                library over <code>/mcp</code>, with a token per person that you
                can revoke at any time.
              </li>
              <li>
                <strong>PDFs convert page by page.</strong> A PDF with some
                scanned pages used to be refused. Now the readable pages convert
                and the missing ones are listed. Tags inside a book's text, such
                as code samples, survive the trip to EPUB.
              </li>
              <li>
                <strong>Helm chart.</strong> Published with every release, at the
                same version number as the app.
              </li>
              <li>
                <strong>Narrower S3 credentials.</strong> A key that can only list,
                read and write objects is enough, such as a Cloudflare R2{' '}
                <em>Object Read &amp; Write</em> token.
              </li>
            </ul>
            <p className="callout-body" style={{ marginTop: '14px' }}>
              Everything else is in the{' '}
              <a
                href="https://github.com/BlackForgeHQ/embookshelf/blob/main/CHANGELOG.md"
                style={{ textDecoration: 'underline' }}
              >
                changelog
              </a>
              .
            </p>
          </div>
        </div>
      </section>

      {/* DEVICE SYNC */}
      <section className="section sync-section section-alt">
        <div className="section-inner">
          <div className="section-label" style={{ textAlign: 'center' }}>Off the server</div>
          <h2 className="section-h2">
            Your books travel<br />on open protocols.
          </h2>
          <p className="section-sub">
            No proprietary client to install. The catalog speaks OPDS, and files
            are files.
          </p>
          <div className="sync-grid-wrap">
            <div className="sync-list">
              <div className="sync-item sync-card">
                <span className="sync-dot" style={{ background: 'oklch(0.45 0.055 115)' }} />
                <div className="sync-name">OPDS 1.2</div>
                <div className="sync-desc">
                  Basic Auth catalog — KOReader, Moon+, FBReader, Marvin, Aldiko
                </div>
              </div>
              <div className="sync-item sync-card">
                <span className="sync-dot" style={{ background: 'oklch(0.48 0.095 45)' }} />
                <div className="sync-name">reMarkable Paper Pro</div>
                <div className="sync-desc">Pair with a one-time code, push from the book page</div>
              </div>
              <div className="sync-item sync-card">
                <span className="sync-dot" style={{ background: 'oklch(0.38 0.048 210)' }} />
                <div className="sync-name">Send to Kindle</div>
                <div className="sync-desc">Your SMTP transport, EPUB and PDF</div>
              </div>
              <div className="sync-item sync-card">
                <span className="sync-dot" style={{ background: 'var(--color-ink-4)' }} />
                <div className="sync-name">Planned</div>
                <div className="sync-desc">Kobo sync, KOReader progress — driver interface is in place</div>
              </div>
            </div>
          </div>
        </div>
      </section>

      {/* PULL QUOTE */}
      <div className="pullquote-wrap">
        <div className="pullquote">
          <blockquote>
            "Reading is the activity. Managing is the overhead. The UI should
            feel like the activity."
          </blockquote>
          <cite>embookshelf Design PRD · 2026</cite>
        </div>
      </div>

      {/* CTA */}
      <section className="cta-section">
        <div className="cta-inner">
          <div className="cta-logo-wrap">
            <img src="/logo-big.png" alt="embookshelf" className="cta-logo" />
          </div>
          <h2 className="cta-h2">
            Ready to shelve<br />
            <em>your collection?</em>
          </h2>
          <p className="cta-sub">
            Open source. Self-hosted. AGPL-3.0. Your data stays on your server.
          </p>
          <div className="cta-actions">
            <a href="https://github.com/BlackForgeHQ/embookshelf" className="btn-hero">
              <GitHubIcon />
              View on GitHub
            </a>
            <a href="#run" className="btn-ghost">
              Quick-start guide
            </a>
          </div>
          <p className="cta-note mono">
            docker pull ghcr.io/blackforgehq/embookshelf:latest
          </p>
        </div>
      </section>
    </>
  )
}
