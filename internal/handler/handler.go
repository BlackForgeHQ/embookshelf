// SPDX-License-Identifier: AGPL-3.0-or-later

package handler

import (
	"context"
	"embed"
	"net/http"
	"time"

	"github.com/blackforge/embookshelf/internal/auth"
	"github.com/blackforge/embookshelf/internal/config"
	"github.com/blackforge/embookshelf/internal/coverstore"
	"github.com/blackforge/embookshelf/internal/fileproc"
	"github.com/blackforge/embookshelf/internal/model"
	"github.com/blackforge/embookshelf/internal/queue"
	"github.com/blackforge/embookshelf/internal/repo"
	"github.com/blackforge/embookshelf/internal/service"
	"github.com/blackforge/embookshelf/internal/sse"
)

// Ensure *service.OIDCService satisfies the nil-safe pattern used in the handler.

type Handler struct {
	cfg            config.Config
	static         embed.FS
	version        string
	commit         string
	lib            *service.LibraryService
	shelf          *service.ShelfService
	auth           *service.AuthService
	bookdrop       *service.BookDropService
	progress       *service.ProgressService
	enrich         *service.EnrichmentService
	providerCfg    *service.ProviderSettingsService
	annotations    *service.AnnotationService
	guides         readingGuideStore
	guideRunner    *service.GuideRunner
	renditions     markdownRenditionStore
	epubRenditions epubRenditionStore
	// mdRequests / epubRequests own "ask for a rendition" — the
	// Start-before-Enqueue ordering and its compensation (#317). The
	// generate chain and the bulk settings run both go through them.
	mdRequests   *service.RenditionRequests
	epubRequests *service.RenditionRequests
	// markdown is the feed guides and EPUBs are built from; nil when the
	// converter pieces are not wired.
	markdown   *service.MarkdownFeed
	audiobooks *service.AudiobookService
	// oidcSettings applies a settings submission as one decision (#195).
	oidcSettings *service.OIDCSettingsService
	stats        *service.StatsService
	readingStats *service.ReadingSessionService
	devices      *service.DeviceService
	oidc         *service.OIDCService
	identities   *repo.IdentityRepo
	search       *service.SearchService
	// appSettings is the app_settings rows behind the settings surfaces.
	// Held as the appSettingsStore interface rather than
	// *repo.AppSettingsRepo so a settings endpoint is reachable in a test
	// with a fake — see settings.go.
	appSettings appSettingsStore
	covers      *coverstore.Store
	// comics is the extract-once page cache behind the comic reader, for
	// the two containers that cannot serve a numbered page cheaply
	// (#329). nil is usable and means "no sharing": every request
	// extracts privately, which is what an install with no data root
	// gets.
	comics *fileproc.PageCache
	hub    *sse.Hub
	queue  queue.Client
	// platform answers the Instance panel's process-health questions and
	// backs the healthcheck's database ping. nil disables both: the
	// healthcheck reports unavailable and the panel shows an unknown row.
	platform platformProbe
	// startedAt is process start, for the Instance panel's uptime. Set in
	// New rather than at package init so a test can construct a Handler
	// with a chosen instant.
	startedAt time.Time
	// libStore powers the file-serve path's BookSource decision
	// (presign vs. local), the comic reader and any other library-aware
	// lookup. Production always wires it; nil (a test that never reaches
	// for bytes) makes every byte-serving route refuse.
	libStore service.LibraryStore
	// primaryHash is the shared warn-and-degrade lookup behind every
	// staleness badge (service.NewPrimaryHash). nil exactly when
	// libStore is nil — sourceStale then reads fresh, the documented
	// empty-hash tolerance.
	primaryHash func(context.Context, model.Book) []byte
	// Email subsystem seams. notifier is always non-nil — its runtime
	// state holds whether SMTP is wired. emailEnabled() consults
	// notifier.Enabled() so admin edits to the EMAIL row hot-reload
	// without a restart. resets + inviteRepo + users back the token
	// flows. ADR-0020. (cipher and emailTpl used to ride along here,
	// carried and asserted but read by nothing — #356.)
	users *repo.UserRepo
	// books is the catalog behind the book-scoped seam. Held as the
	// bookStore interface rather than *repo.BookRepo so a book-scoped
	// handler body can be driven against a fake.
	books      bookStore
	notifier   *service.Notifier
	resets     *service.PasswordResetService
	inviteRepo *repo.UserInviteRepo
	// Forward-auth (ADR-0022). fwdAuthHolder carries the runtime
	// CIDR/header config — atomically swappable so settings saves
	// hot-reload without a restart. fwdAuth is the resolver invoked
	// by the middleware on a trusted-IP hit.
	fwdAuthHolder *auth.ForwardAuthHolder
	fwdAuth       auth.ForwardAuthResolver
	// MCP (ADR-0039). mcp is the runtime on/off switch, republished by
	// the MCP settings save; apiTokens mints, lists and revokes the
	// personal access tokens MCP clients authenticate with.
	mcp       *service.MCPSwitch
	apiTokens apiTokenManager
	// mcpServer is the /mcp endpoint itself, behind the switch and the
	// bearer middleware.
	mcpServer http.Handler
}

// The Handler's dependencies are split by whether the code actually
// tolerates their absence.
//
// Required seams are constructor arguments — Platform, Library,
// Discovery, Account and Email each take theirs positionally, so leaving
// one out is a compile error at the composition root. This exists
// because it did not: ProviderCfg was declared on a 31-field Deps struct
// and never assigned, and the zero value sailed through to a nil
// dereference on every provider settings request.
//
// Options holds the seams that genuinely may be nil. Every one of them is
// nil-guarded at its use site, and that guard is a deliberate degrade —
// no storage backend configured, no OIDC provider set up, no worker pool.

// Platform carries process-level facts and the two fan-out primitives
// every surface can reach for.
type PlatformDeps struct {
	cfg      config.Config
	static   embed.FS
	version  string
	commit   string
	hub      *sse.Hub
	platform platformProbe
}

// NewPlatform builds the platform group.
func NewPlatformDeps(
	cfg config.Config,
	static embed.FS,
	version, commit string,
	hub *sse.Hub,
	platform platformProbe,
) PlatformDeps {
	return PlatformDeps{
		cfg: cfg, static: static, version: version, commit: commit,
		hub: hub, platform: platform,
	}
}

// Library carries the book-and-shelf surfaces: the catalog, its
// containers, the ingest staging area and per-user reading position.
type LibraryDeps struct {
	lib      *service.LibraryService
	shelf    *service.ShelfService
	books    *repo.BookRepo
	bookdrop *service.BookDropService
	progress *service.ProgressService
}

// NewLibrary builds the library group.
func NewLibraryDeps(
	lib *service.LibraryService,
	shelf *service.ShelfService,
	books *repo.BookRepo,
	bookdrop *service.BookDropService,
	progress *service.ProgressService,
) LibraryDeps {
	return LibraryDeps{lib: lib, shelf: shelf, books: books, bookdrop: bookdrop, progress: progress}
}

// Discovery carries the surfaces that find, describe or measure books
// rather than storing them.
type DiscoveryDeps struct {
	enrich       *service.EnrichmentService
	providerCfg  *service.ProviderSettingsService
	search       *service.SearchService
	stats        *service.StatsService
	readingStats *service.ReadingSessionService
	annotations  *service.AnnotationService
	guides       *repo.BookReadingGuideRepo
	guideRunner  *service.GuideRunner
	// Renditions is the converter subsystem's group (ADR-0033/0034):
	// derived from a book like a guide, so it lives with discovery.
	renditions RenditionDeps
	// Audiobook generation (ADR-0025 — ADR-0028). Narration is discovery
	// in the same sense a reading guide is: derived from a book rather
	// than stored with it.
	audiobooks *service.AudiobookService
}

// RenditionDeps groups the converter subsystem's handler seams — the
// two tracking repos and their request modules travel together, so they are
// one argument to NewDiscoveryDeps rather than three positional slots
// free to be shuffled (#303).
type RenditionDeps struct {
	Markdown *repo.BookMarkdownRenditionRepo
	Epub     *repo.BookEpubRenditionRepo
	// MarkdownRequests / EpubRequests are the request modules bound to
	// the two repos above at the composition root, so the rows and the
	// job args cannot be paired wrong here.
	MarkdownRequests *service.RenditionRequests
	EpubRequests     *service.RenditionRequests
	// Feed reads the Markdown rendition, requesting it when it is missing
	// or stale — the guide and EPUB jobs' own source.
	Feed *service.MarkdownFeed
}

// NewDiscovery builds the discovery group.
func NewDiscoveryDeps(
	enrich *service.EnrichmentService,
	providerCfg *service.ProviderSettingsService,
	search *service.SearchService,
	stats *service.StatsService,
	readingStats *service.ReadingSessionService,
	annotations *service.AnnotationService,
	guides *repo.BookReadingGuideRepo,
	guideRunner *service.GuideRunner,
	renditions RenditionDeps,
	audiobooks *service.AudiobookService,
) DiscoveryDeps {
	return DiscoveryDeps{
		enrich: enrich, providerCfg: providerCfg, search: search,
		stats: stats, readingStats: readingStats, annotations: annotations,
		guides: guides, guideRunner: guideRunner,
		renditions: renditions,
		audiobooks: audiobooks,
	}
}

// Account carries identity, instance settings and the user's own
// devices.
type AccountDeps struct {
	auth        *service.AuthService
	users       *repo.UserRepo
	devices     *service.DeviceService
	appSettings *repo.AppSettingsRepo
}

// NewAccount builds the account group.
func NewAccountDeps(
	auth *service.AuthService,
	users *repo.UserRepo,
	devices *service.DeviceService,
	appSettings *repo.AppSettingsRepo,
) AccountDeps {
	return AccountDeps{auth: auth, users: users, devices: devices, appSettings: appSettings}
}

// MCPDeps carries the MCP surface (ADR-0039): the instance switch, the
// personal access tokens clients authenticate with, and the server
// mounted at /mcp.
type MCPDeps struct {
	mcp       *service.MCPSwitch
	apiTokens *service.APITokenService
	server    http.Handler
}

// NewMCPDeps builds the MCP group.
func NewMCPDeps(
	mcp *service.MCPSwitch,
	apiTokens *service.APITokenService,
	server http.Handler,
) MCPDeps {
	return MCPDeps{mcp: mcp, apiTokens: apiTokens, server: server}
}

// Email carries the delivery subsystem (ADR-0020). Notifier is always
// non-nil; whether email is actually on is runtime state it holds, which
// emailEnabled() consults so admin edits hot-reload without a restart.
type EmailDeps struct {
	notifier   *service.Notifier
	resets     *service.PasswordResetService
	inviteRepo *repo.UserInviteRepo
}

// NewEmail builds the email group.
func NewEmailDeps(
	notifier *service.Notifier,
	resets *service.PasswordResetService,
	inviteRepo *repo.UserInviteRepo,
) EmailDeps {
	return EmailDeps{notifier: notifier, resets: resets, inviteRepo: inviteRepo}
}

// Options are the seams a *test literal* may leave absent. Each is
// nil-guarded where it is used, and nil selects a documented fallback
// rather than an error — but be honest about who produces the nils:
// the one composition root (app.Build) fills every field on every
// install today, and its wiring test asserts so. The nil arms are
// reachable from handler tests that build partial &Handler{} literals,
// and they are kept for that: deleting a guard makes the partial-
// literal style panic, not a production install misbehave (#356 —
// this doc used to present the nils as product states).
type Options struct {
	// LibStore powers the file-serve path's presign-vs-local decision.
	// nil makes every byte-serving route refuse; no current build
	// produces it.
	LibStore service.LibraryStore
	// OIDC and Identities are wired unconditionally; whether a provider
	// is *enabled* is runtime state on the settings rows, not a nil here.
	OIDC       *service.OIDCService
	Identities *repo.IdentityRepo
	// Covers is the pre-approval cover store; nil disables cover serving.
	Covers *coverstore.Store
	// Comics is the comic page cache. nil still pages every container —
	// unshared, one extraction per request — so a deployment without a
	// data root loses the amortisation and nothing else.
	Comics *fileproc.PageCache
	// Queue is the worker pool. nil means jobs are not dispatched.
	Queue queue.Client
	// FwdAuthHolder carries the runtime CIDR/header config, atomically
	// swappable so settings saves hot-reload. FwdAuth is the resolver the
	// middleware invokes on a trusted-IP hit. Both nil disables
	// forward-auth and every request falls through to RequireAuth.
	// ADR-0022.
	FwdAuthHolder *auth.ForwardAuthHolder
	FwdAuth       auth.ForwardAuthResolver
}

// New assembles the Handler. The six required groups are positional, so
// a seam added to any of them fails the build until the composition root
// supplies it.
func New(p PlatformDeps, l LibraryDeps, d DiscoveryDeps, a AccountDeps, e EmailDeps, m MCPDeps, opts Options) *Handler {
	return &Handler{
		cfg: p.cfg, static: p.static, version: p.version, commit: p.commit, hub: p.hub,
		platform: p.platform, startedAt: time.Now(),

		lib: l.lib, shelf: l.shelf, books: l.books, bookdrop: l.bookdrop, progress: l.progress,

		enrich: d.enrich, providerCfg: d.providerCfg, search: d.search,
		stats: d.stats, readingStats: d.readingStats, annotations: d.annotations,
		guides: newReadingGuideStore(d.guides), guideRunner: d.guideRunner,
		renditions:     newMarkdownRenditionStore(d.renditions.Markdown),
		epubRenditions: newEpubRenditionStore(d.renditions.Epub),
		mdRequests:     d.renditions.MarkdownRequests,
		epubRequests:   d.renditions.EpubRequests,
		markdown:       d.renditions.Feed,
		audiobooks:     d.audiobooks,

		auth: a.auth, users: a.users, devices: a.devices,
		appSettings: newAppSettingsStore(a.appSettings),

		mcp: m.mcp, apiTokens: newAPITokenManager(m.apiTokens), mcpServer: m.server,

		notifier: e.notifier, resets: e.resets, inviteRepo: e.inviteRepo,

		libStore: opts.LibStore, primaryHash: newPrimaryHash(opts.LibStore),
		oidc: opts.OIDC, identities: opts.Identities,
		oidcSettings: newOIDCSettingsService(a.appSettings, opts.OIDC),
		covers:       opts.Covers, comics: opts.Comics, queue: opts.Queue,
		fwdAuthHolder: opts.FwdAuthHolder, fwdAuth: opts.FwdAuth,
	}
}

// newAppSettingsStore holds the settings repo behind the handler tier's
// interface, keeping a missing repo a nil interface.
//
// The explicit check is the same trap newOIDCSettingsService documents
// below: a nil *AppSettingsRepo stored straight into an interface field
// is not a nil interface, so the `h.appSettings == nil` degrades that
// answer 503 would sail past their guard and panic instead.
func newAppSettingsStore(r *repo.AppSettingsRepo) appSettingsStore {
	if r == nil {
		return nil
	}
	return r
}

// newOIDCSettingsService wires the module that applies an OIDC settings
// submission, or nothing when there is no settings repo to write to.
//
// The guard is passed as a typed nil-check rather than straight through:
// a nil *OIDCService in an interface field is not a nil interface, and
// the module would call it.
func newOIDCSettingsService(
	appSettings *repo.AppSettingsRepo,
	oidc *service.OIDCService,
) *service.OIDCSettingsService {
	if appSettings == nil {
		return nil
	}
	rows := service.AppSettingsOIDCRows{Repo: appSettings}
	if oidc == nil {
		return service.NewOIDCSettingsService(rows, nil)
	}
	return service.NewOIDCSettingsService(rows, oidc)
}

// newAPITokenManager keeps a missing service a nil interface, for the
// same typed-nil reason newAppSettingsStore spells out.
func newAPITokenManager(s *service.APITokenService) apiTokenManager {
	if s == nil {
		return nil
	}
	return s
}

// mcpEnabled reports whether the admin has switched MCP on. A Handler
// without the switch (a partial test literal) reads as off.
func (h *Handler) mcpEnabled() bool {
	return h.mcp.Enabled()
}

// emailEnabled reports whether the email subsystem is wired and on.
// Handlers gate the feature on this so feature-disabled installs
// return 503 EMAIL_DISABLED uniformly. Reload via SettingsEmailUpdate
// flips the runtime state without a restart. ADR-0020.
func (h *Handler) emailEnabled() bool {
	return h.notifier != nil && h.notifier.Enabled()
}

// Secure reports whether the session cookie should be marked Secure.
func (h *Handler) Secure() bool { return false }
