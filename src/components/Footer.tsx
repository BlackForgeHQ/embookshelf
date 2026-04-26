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
        <a href="https://github.com/blackforge/embookshelf">GitHub</a>
        <a href="#">Docs</a>
        <a href="#">OPDS</a>
        <a href="#">Changelog</a>
      </div>
      <div className="footer-license">AGPL-3.0 · Self-hosted · No telemetry by default</div>
    </footer>
  )
}
