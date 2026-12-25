# embookshelf landing site

The marketing site at <https://embookshelf.blackforge.tech>. One prerendered
page, served as static files by Cloudflare Workers. It is not part of the
embookshelf binary, image or releases.

```bash
bun install
bun run dev         # http://localhost:3000
bun run typecheck   # needs Bun 1.5+
bun run build       # prerenders into dist/client
```

The page is `src/routes/index.tsx`; styles and colours are in `src/styles.css`.

Cloudflare builds every push: `main` goes live, other branches get a preview
link on their pull request.
