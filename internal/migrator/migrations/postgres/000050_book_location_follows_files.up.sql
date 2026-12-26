-- The primary files row decides where a book lives, and FileRepo.Move now
-- keeps the other two records on it. This brings the rows written before
-- that into line, once:
--
--   * a library scan that found a renamed folder moved the files row and
--     left books.folder_path and books.path on the old one;
--   * a folder rename left book_markdown_renditions.location on the key the
--     file had been moved from.
--
-- Skipped: a file the last scan could not find, whose row is no evidence,
-- and an absolute location (ADR-0030), which cannot name a folder in the
-- library.
UPDATE books b
SET path = p.location,
    folder_path = p.folder
FROM (
    SELECT DISTINCT ON (f.book_id)
           f.book_id, f.location, f.missing_since,
           NULLIF(regexp_replace(f.location, '/?[^/]*$', ''), '') AS folder
    FROM files f
    JOIN books fb ON fb.id = f.book_id
    ORDER BY f.book_id, (f.format = fb.format) DESC, f.id
) p
WHERE p.book_id = b.id
  AND p.missing_since IS NULL
  AND NOT starts_with(p.location, '/')
  AND NULLIF(b.folder_path, '') IS DISTINCT FROM p.folder;

UPDATE book_markdown_renditions m
SET location = b.folder_path || '/' || regexp_replace(m.location, '^.*/', '')
FROM books b
WHERE b.id = m.book_id
  AND b.folder_path <> ''
  AND m.location <> ''
  AND NOT starts_with(m.location, b.folder_path || '/');
