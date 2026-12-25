export default function Footer() {
  return (
    <footer className="site-footer">
      <div className="footer-brand">
        <div className="footer-logo">
          <img src="/logo.png" alt="embookshelf" />
        </div>
        <span className="footer-name">embookshelf</span>
      </div>
      <div className="footer-links">
        <a href="https://github.com/BlackForgeHQ/embookshelf">GitHub</a>
        <a href="https://github.com/BlackForgeHQ/embookshelf/tree/main/docs">Docs</a>
        <a href="#config">Config</a>
        <a href="https://github.com/BlackForgeHQ/embookshelf/blob/main/CHANGELOG.md">Changelog</a>
      </div>
      <div className="footer-license">AGPL-3.0 · Self-hosted · Postgres · No telemetry unless you enable it</div>
    </footer>
  )
}
