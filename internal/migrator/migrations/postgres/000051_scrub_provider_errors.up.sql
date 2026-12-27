-- A provider's last error used to hold the address it had called, and
-- Google Books takes its API key in the address. The admin page shows this
-- column. The next failure writes a new one, without an address in it.
UPDATE provider_settings
SET last_error = ''
WHERE last_error LIKE '%://%';
