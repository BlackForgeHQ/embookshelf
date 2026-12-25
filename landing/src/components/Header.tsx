export default function Header() {
  return (
    <nav className="site-nav">
      <a href="#" className="nav-brand">
        <div className="nav-logo">
          <img src="/logo.png" alt="embookshelf" />
        </div>
        <span className="nav-wordmark">embookshelf</span>
      </a>

      <div className="nav-links">
        <a href="#features">Features</a>
        <a href="#formats">Formats</a>
        <a href="#ai">AI</a>
        <a href="#run">Run it</a>
        <a href="#config">Config</a>
        <a href="https://github.com/BlackForgeHQ/embookshelf">GitHub</a>
      </div>

      <a href="https://github.com/BlackForgeHQ/embookshelf" className="nav-cta">
        Get started
        <svg
          width="14"
          height="14"
          viewBox="0 0 24 24"
          fill="none"
          stroke="currentColor"
          strokeWidth="1.5"
          strokeLinecap="round"
          strokeLinejoin="round"
        >
          <path d="M4 12h16M14 6l6 6-6 6" />
        </svg>
      </a>
    </nav>
  )
}
