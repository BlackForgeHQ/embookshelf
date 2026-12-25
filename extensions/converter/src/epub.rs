//! Markdown → EPUB3 (ADR-0034 §3).
//!
//! An EPUB is a zip of XHTML plus an OPF manifest; pulldown-cmark
//! renders the markdown and this module hand-builds the container —
//! the "heavy dependency" ADR-0033 feared for this stage turned out to
//! be unnecessary. Chapters split on H1 headings — a PDF's top-level
//! bookmarks when it has them (ADR-0040) — or on H2s when the text has
//! a single H1 over several H2s, with a single-chapter fallback for
//! headingless text.

use std::io::Write;

use pulldown_cmark::{html, Event, Options, Parser};
use zip::write::SimpleFileOptions;
use zip::{CompressionMethod, ZipWriter};

const CONTAINER_XML: &str = r#"<?xml version="1.0" encoding="UTF-8"?>
<container version="1.0" xmlns="urn:oasis:names:tc:opendocument:xmlns:container">
  <rootfiles>
    <rootfile full-path="OEBPS/content.opf" media-type="application/oebps-package+xml"/>
  </rootfiles>
</container>
"#;

pub struct EpubRequest {
    pub markdown: String,
    pub title: String,
    pub author: String,
    pub language: String,
}

/// Render a complete EPUB3 container. Deterministic for a given input —
/// no timestamps, no random identifiers — so regeneration of unchanged
/// markdown produces identical bytes.
pub fn render(req: &EpubRequest) -> Result<Vec<u8>, String> {
    if req.markdown.trim().is_empty() {
        return Err("markdown is empty: nothing to render".to_string());
    }
    let title = non_empty(&req.title, "Untitled");
    let language = non_empty(&req.language, "en");

    let chapters = split_chapters(&req.markdown);

    let mut zip = ZipWriter::new(std::io::Cursor::new(Vec::new()));
    let stored = SimpleFileOptions::default().compression_method(CompressionMethod::Stored);
    let deflated = SimpleFileOptions::default().compression_method(CompressionMethod::Deflated);

    // The OCF spec: `mimetype` first, uncompressed, no extra field.
    zip.start_file("mimetype", stored).map_err(zip_err)?;
    zip.write_all(b"application/epub+zip").map_err(io_err)?;

    zip.start_file("META-INF/container.xml", deflated)
        .map_err(zip_err)?;
    zip.write_all(CONTAINER_XML.as_bytes()).map_err(io_err)?;

    zip.start_file("OEBPS/content.opf", deflated)
        .map_err(zip_err)?;
    zip.write_all(opf(title, &req.author, language, chapters.len()).as_bytes())
        .map_err(io_err)?;

    zip.start_file("OEBPS/nav.xhtml", deflated)
        .map_err(zip_err)?;
    zip.write_all(nav(title, &chapters).as_bytes())
        .map_err(io_err)?;

    for (i, ch) in chapters.iter().enumerate() {
        zip.start_file(format!("OEBPS/chapter-{}.xhtml", i + 1), deflated)
            .map_err(zip_err)?;
        zip.write_all(chapter_xhtml(&ch.title, &ch.markdown).as_bytes())
            .map_err(io_err)?;
    }

    let cursor = zip.finish().map_err(zip_err)?;
    Ok(cursor.into_inner())
}

struct Chapter {
    title: String,
    markdown: String,
}

/// Split on the chapter heading level (chapter_marker), keeping each
/// heading with its body. Fenced code blocks are respected — a `# `
/// inside one is code, not a chapter boundary.
fn split_chapters(markdown: &str) -> Vec<Chapter> {
    let marker = chapter_marker(markdown);
    let mut chapters: Vec<Chapter> = Vec::new();
    let mut current = String::new();
    let mut current_title = String::new();
    let mut in_fence = false;

    for line in markdown.lines() {
        let trimmed = line.trim_start();
        if trimmed.starts_with("```") || trimmed.starts_with("~~~") {
            in_fence = !in_fence;
        }
        if !in_fence && line.starts_with(marker) {
            if !current.trim().is_empty() {
                chapters.push(Chapter {
                    title: current_title.clone(),
                    markdown: current.clone(),
                });
            }
            current_title = line[marker.len()..].trim().to_string();
            current = String::new();
        }
        current.push_str(line);
        current.push('\n');
    }
    if !current.trim().is_empty() {
        chapters.push(Chapter {
            title: current_title,
            markdown: current,
        });
    }
    if chapters.is_empty() {
        chapters.push(Chapter {
            title: String::new(),
            markdown: markdown.to_string(),
        });
    }
    chapters
}

/// chapter_marker picks the heading level chapters split on: `# ` when
/// the text has two or more H1s, `## ` when it has a single H1 (or none)
/// over two or more H2s — the shape a PDF without bookmarks converts to,
/// its title the only H1 and its chapters H2s — else `# `.
fn chapter_marker(markdown: &str) -> &'static str {
    let (mut h1, mut h2, mut in_fence) = (0, 0, false);
    for line in markdown.lines() {
        let trimmed = line.trim_start();
        if trimmed.starts_with("```") || trimmed.starts_with("~~~") {
            in_fence = !in_fence;
        } else if !in_fence && line.starts_with("# ") {
            h1 += 1;
        } else if !in_fence && line.starts_with("## ") {
            h2 += 1;
        }
    }
    if h1 < 2 && h2 >= 2 {
        "## "
    } else {
        "# "
    }
}

fn chapter_xhtml(title: &str, markdown: &str) -> String {
    format!(
        r#"<?xml version="1.0" encoding="UTF-8"?>
<html xmlns="http://www.w3.org/1999/xhtml" xmlns:epub="http://www.idpf.org/2007/ops">
<head><title>{}</title></head>
<body>
{}
</body>
</html>
"#,
        escape(title),
        body_xhtml(markdown)
    )
}

/// The inline markup pdf-inspector writes around text. Any other `<` in
/// the markdown is the book's own text, which the engine does not escape.
const ENGINE_TAGS: [&str; 8] = [
    "<u>", "</u>", "<s>", "</s>", "<sup>", "</sup>", "<sub>", "</sub>",
];

/// Stands in for a literal `<` while the markdown is parsed, so a line
/// opening with `<script>` cannot start an HTML block. Free to use:
/// `illegal_in_xml` strips it from the text first.
const LITERAL_LT: char = '\u{1}';

/// Markdown → well-formed XHTML. Engine tags survive when they pair up
/// inside one element; every other tag is escaped and shown as text.
fn body_xhtml(markdown: &str) -> String {
    let markdown = markdown.replace(illegal_in_xml, "");
    let mut source = String::with_capacity(markdown.len());
    for (i, c) in markdown.char_indices() {
        let literal = c == '<' && !ENGINE_TAGS.iter().any(|t| markdown[i..].starts_with(t));
        source.push(if literal { LITERAL_LT } else { c });
    }

    let options = Options::ENABLE_TABLES | Options::ENABLE_STRIKETHROUGH;
    let events: Vec<Event> = Parser::new_ext(&source, options).collect();
    let mut paired = vec![false; events.len()];
    let mut open: Vec<usize> = Vec::new();
    for (i, event) in events.iter().enumerate() {
        match event {
            Event::Start(_) => open.push(i),
            // Closing an element drops the engine tags left open in it.
            Event::End(_) => {
                while matches!(open.pop(), Some(j) if !matches!(events[j], Event::Start(_))) {}
            }
            Event::InlineHtml(tag) => match (tag.strip_prefix("</"), open.last()) {
                (None, _) => open.push(i),
                (Some(name), Some(&j)) if matches!(&events[j], Event::InlineHtml(t) if t[1..] == *name) =>
                {
                    paired[i] = true;
                    paired[j] = true;
                    open.pop();
                }
                _ => {}
            },
            _ => {}
        }
    }

    let mut body = String::new();
    html::push_html(
        &mut body,
        events
            .into_iter()
            .zip(paired)
            .map(|(event, paired)| match event {
                Event::InlineHtml(tag) if !paired => Event::Text(tag),
                Event::Html(tag) => Event::Text(tag),
                event => event,
            }),
    );
    // Again after parsing: an entity such as `&#2;` decodes to one.
    body.replace(LITERAL_LT, "&lt;").replace(illegal_in_xml, "")
}

/// Characters XML 1.0 cannot carry, escaped or not (and the C1 controls,
/// which it can but no reader shows).
fn illegal_in_xml(c: char) -> bool {
    (c.is_control() && !matches!(c, '\t' | '\n' | '\r')) || matches!(c, '\u{fffe}' | '\u{ffff}')
}

fn opf(title: &str, author: &str, language: &str, chapter_count: usize) -> String {
    let mut manifest = String::from(
        r#"    <item id="nav" href="nav.xhtml" media-type="application/xhtml+xml" properties="nav"/>
"#,
    );
    let mut spine = String::new();
    for i in 1..=chapter_count {
        manifest.push_str(&format!(
            "    <item id=\"chapter-{i}\" href=\"chapter-{i}.xhtml\" media-type=\"application/xhtml+xml\"/>\n"
        ));
        spine.push_str(&format!("    <itemref idref=\"chapter-{i}\"/>\n"));
    }
    let creator = if author.trim().is_empty() {
        String::new()
    } else {
        format!("    <dc:creator>{}</dc:creator>\n", escape(author))
    };
    format!(
        r#"<?xml version="1.0" encoding="UTF-8"?>
<package xmlns="http://www.idpf.org/2007/opf" version="3.0" unique-identifier="uid">
  <metadata xmlns:dc="http://purl.org/dc/elements/1.1/">
    <dc:identifier id="uid">urn:embookshelf:generated:{}</dc:identifier>
    <dc:title>{}</dc:title>
{}    <dc:language>{}</dc:language>
    <meta property="dcterms:modified">1970-01-01T00:00:00Z</meta>
  </metadata>
  <manifest>
{}  </manifest>
  <spine>
{}  </spine>
</package>
"#,
        escape(title),
        escape(title),
        creator,
        escape(language),
        manifest,
        spine
    )
}

fn nav(title: &str, chapters: &[Chapter]) -> String {
    let mut items = String::new();
    for (i, ch) in chapters.iter().enumerate() {
        let label = if ch.title.is_empty() {
            format!("Chapter {}", i + 1)
        } else {
            ch.title.clone()
        };
        items.push_str(&format!(
            "      <li><a href=\"chapter-{}.xhtml\">{}</a></li>\n",
            i + 1,
            escape(&label)
        ));
    }
    format!(
        r#"<?xml version="1.0" encoding="UTF-8"?>
<html xmlns="http://www.w3.org/1999/xhtml" xmlns:epub="http://www.idpf.org/2007/ops">
<head><title>{}</title></head>
<body>
  <nav epub:type="toc">
    <ol>
{}    </ol>
  </nav>
</body>
</html>
"#,
        escape(title),
        items
    )
}

fn non_empty<'a>(s: &'a str, fallback: &'a str) -> &'a str {
    if s.trim().is_empty() {
        fallback
    } else {
        s.trim()
    }
}

fn escape(s: &str) -> String {
    s.replace(illegal_in_xml, "")
        .replace('&', "&amp;")
        .replace('<', "&lt;")
        .replace('>', "&gt;")
        .replace('"', "&quot;")
}

fn zip_err(e: zip::result::ZipError) -> String {
    format!("build epub container: {e}")
}

fn io_err(e: std::io::Error) -> String {
    format!("write epub entry: {e}")
}
