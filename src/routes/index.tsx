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
              A private library for every book you own. EPUB, PDF, comics,
              audiobooks — organised, readable, and fully yours. No cloud. No
              subscription. No compromises.
            </p>
            <div className="hero-actions">
              <a href="https://github.com/blackforgehq/embookshelf" className="btn-hero">
                <GitHubIcon />
                View on GitHub
              </a>
              <a href="#deploy" className="btn-ghost">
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
                Docker Compose
              </a>
            </div>
            <p className="hero-note mono">
              No account required · runs on any server · Kobo & KOReader sync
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
              <div className="stat-num">
                5<span>+</span>
              </div>
              <div className="stat-label">Format families</div>
              <div className="stat-sub">EPUB, PDF, CBZ/CBR, audiobook, MOBI</div>
            </div>
            <div className="stat-item">
              <div className="stat-num">4</div>
              <div className="stat-label">Metadata sources</div>
              <div className="stat-sub">Google Books, Open Library, Amazon, embedded</div>
            </div>
            <div className="stat-item">
              <div className="stat-num">3</div>
              <div className="stat-label">Auth methods</div>
              <div className="stat-sub">Local JWT, OIDC, reverse-proxy headers</div>
            </div>
            <div className="stat-item">
              <div className="stat-num">
                1<span>×</span>
              </div>
              <div className="stat-label">Container</div>
              <div className="stat-sub">Single Docker image, zero external services</div>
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
                PDF, EPUB, CBX, and audiobook readers — all in the browser.
                Custom fonts, theme and layout preferences saved per user.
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
              <div className="feature-h3">Rich metadata</div>
              <p className="feature-p">
                Auto-fetch covers, descriptions, series info, and ratings from
                Google Books, Open Library, and Amazon. Edit everything
                manually.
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
              <div className="feature-h3">Magic shelves</div>
              <p className="feature-p">
                Rule-based dynamic shelves that auto-populate: "Essays, rated
                4★+" or "Unread, added this year". They update themselves.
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
                Watch a folder. Drop files in. embookshelf detects, extracts
                metadata, fetches covers, and queues them for your review.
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
                <rect x="5" y="2" width="14" height="20" rx="2" />
                <path d="M12 18h.01" />
              </svg>
              <div className="feature-h3">Device sync</div>
              <p className="feature-p">
                Full Kobo sync — library, progress, shelves, and thumbnails.
                KOReader progress sync. OPDS for anything else.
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
              <div className="feature-h3">Multi-user</div>
              <p className="feature-p">
                Per-user shelves, reading progress, annotations, and
                preferences. Admin and user roles. OIDC for your home IdP.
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
                Most digital libraries are EPUB-centric. embookshelf treats
                every format as first-class, with a dedicated reader and
                metadata extractor for each.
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
                  <span className="format-name">EPUB 2 & 3</span>
                  <span className="format-note">Custom fonts · reflowable</span>
                </div>
                <div className="format-item">
                  <span className="format-badge pdf">PDF</span>
                  <span className="format-name">PDF</span>
                  <span className="format-note">pdf.js · per-page canvas</span>
                </div>
                <div className="format-item">
                  <span className="format-badge">MOBI</span>
                  <span className="format-name">MOBI · AZW3 · FB2</span>
                  <span className="format-note">Metadata extraction</span>
                </div>
                <div className="format-item">
                  <span className="format-badge cbz">CBZ</span>
                  <span className="format-name">CBZ · CBR · CB7</span>
                  <span className="format-note">ComicInfo.xml · manga mode</span>
                </div>
                <div className="format-item">
                  <span className="format-badge audio">M4B</span>
                  <span className="format-name">MP3 · M4A · M4B</span>
                  <span className="format-note">Chapter nav · playback speed</span>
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
                Play Books — as its default reading face. Margins, line height,
                font size, and theme are saved per-user.
              </p>
              <ul className="reader-checklist">
                <li>
                  <CheckIcon />
                  Drop cap, hanging punctuation, justified text
                </li>
                <li>
                  <CheckIcon />
                  Table of contents sidebar, bookmarks, highlights
                </li>
                <li>
                  <CheckIcon />
                  Chrome fades after 2 seconds — text only
                </li>
                <li>
                  <CheckIcon />
                  Reading session tracking, time estimates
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

      {/* DEPLOY */}
      <section className="section section-alt" id="deploy">
        <div className="section-inner">
          <div className="two-col">
            <div>
              <div className="section-label">Deploy</div>
              <h2 className="section-h2">
                On your server,<br />in five minutes.
              </h2>
              <p className="section-sub">
                One Docker image. Point it at your book directory. Open your
                browser. That's it. No external services, no account, no
                telemetry unless you opt in.
              </p>
              <div className="sync-list" style={{ marginTop: '28px' }}>
                <div className="sync-item">
                  <span className="sync-dot" style={{ background: 'oklch(0.58 0.12 140)' }} />
                  <div>
                    <div className="sync-name">Docker Compose</div>
                    <div className="sync-desc">Recommended · single container</div>
                  </div>
                </div>
                <div className="sync-item">
                  <span className="sync-dot" style={{ background: 'var(--color-editorial-accent)' }} />
                  <div>
                    <div className="sync-name">Kubernetes</div>
                    <div className="sync-desc">Helm chart provided</div>
                  </div>
                </div>
                <div className="sync-item">
                  <span className="sync-dot" style={{ background: 'oklch(0.58 0.015 250)' }} />
                  <div>
                    <div className="sync-name">Podman</div>
                    <div className="sync-desc">Rootless containers</div>
                  </div>
                </div>
                <div className="sync-item">
                  <span className="sync-dot" style={{ background: 'var(--color-ink-4)' }} />
                  <div>
                    <div className="sync-name">Bare metal</div>
                    <div className="sync-desc">Single binary, MariaDB</div>
                  </div>
                </div>
              </div>
            </div>

            <div>
              <div className="deploy-block">
                <div className="deploy-label">compose.yml</div>
                <pre className="deploy-code">
                  <span className="comment"># Minimum working config</span>
                  {'\n'}services:{'\n'}  embookshelf:{'\n'}    image: <span className="accent">ghcr.io/embookshelf/embookshelf</span>
                  {'\n'}    ports: ["<span className="green">6060</span>:6060"]{'\n'}    volumes:{'\n'}      - <span className="accent">./books:/books</span>
                  {'\n'}      - <span className="accent">./data:/app/data</span>
                  {'\n'}    environment:{'\n'}      DISK_TYPE: LOCAL{'\n'}      DATABASE_URL: <span className="green">sqlite:///app/data/db</span>
                  {'\n\n'}<span className="comment"># docker compose up -d</span>
                  {'\n'}<span className="comment"># Open http://localhost:6060</span>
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
                <span>Minimum 512 MB RAM. Recommended 1 GB+ for large libraries.</span>
              </div>
            </div>
          </div>
        </div>
      </section>

      {/* DEVICE SYNC */}
      <section className="section sync-section">
        <div className="section-inner">
          <div className="section-label" style={{ textAlign: 'center' }}>Device sync</div>
          <h2 className="section-h2">
            Reads on every device,<br />progress everywhere.
          </h2>
          <p className="section-sub">
            embookshelf speaks the protocols your devices already understand.
          </p>
          <div className="sync-grid-wrap">
            <div className="sync-list">
              <div className="sync-item sync-card">
                <span className="sync-dot" style={{ background: 'oklch(0.48 0.095 45)' }} />
                <div className="sync-name">Kobo</div>
                <div className="sync-desc">
                  Full sync — library, progress, shelves, thumbnails
                </div>
              </div>
              <div className="sync-item sync-card">
                <span className="sync-dot" style={{ background: 'oklch(0.38 0.048 210)' }} />
                <div className="sync-name">KOReader</div>
                <div className="sync-desc">Reading progress sync</div>
              </div>
              <div className="sync-item sync-card">
                <span className="sync-dot" style={{ background: 'oklch(0.45 0.055 115)' }} />
                <div className="sync-name">OPDS</div>
                <div className="sync-desc">Moon+, FBReader, Aldiko, Marvin</div>
              </div>
              <div className="sync-item sync-card">
                <span className="sync-dot" style={{ background: 'oklch(0.38 0.055 340)' }} />
                <div className="sync-name">Hardcover</div>
                <div className="sync-desc">Reading status & wishlist</div>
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
            <a href="https://github.com/blackforgehq/embookshelf" className="btn-hero">
              <GitHubIcon />
              View on GitHub
            </a>
            <a href="#deploy" className="btn-ghost">
              Quick-start guide
            </a>
          </div>
          <p className="cta-note">
            booklore/embookshelf · docker pull ghcr.io/embookshelf/embookshelf
          </p>
        </div>
      </section>
    </>
  )
}
