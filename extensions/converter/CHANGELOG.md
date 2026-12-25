# Changelog

## [0.1.5](https://github.com/BlackForgeHQ/embookshelf/compare/embookshelf-converter-v0.1.4...embookshelf-converter-v0.1.5) (2026-12-25)


### Bug Fixes

* **converter:** show tags in a book's text instead of emitting them ([#429](https://github.com/BlackForgeHQ/embookshelf/issues/429)) ([a99b1e4](https://github.com/BlackForgeHQ/embookshelf/commit/a99b1e400b321ee89ec4170ada5e1a7527e7804e))
* **deps:** patch vulnerable zip and klauspost/compress, repair Dependabot ([#416](https://github.com/BlackForgeHQ/embookshelf/issues/416)) ([cc034c6](https://github.com/BlackForgeHQ/embookshelf/commit/cc034c6ce8e22ad7ba52c4666481f3e06c27891e))

## [0.1.4](https://github.com/BlackForgeHQ/embookshelf/compare/embookshelf-converter-v0.1.3...embookshelf-converter-v0.1.4) (2026-11-19)


### Features

* **converter:** convert PDFs page by page and record missing pages ([#401](https://github.com/BlackForgeHQ/embookshelf/issues/401)) ([06a5080](https://github.com/BlackForgeHQ/embookshelf/commit/06a50802688ba57eaf8fdd9b4247449accc37b78))

## [0.1.3](https://github.com/BlackForgeHQ/embookshelf/compare/embookshelf-converter-v0.1.2...embookshelf-converter-v0.1.3) (2026-11-09)


### Bug Fixes

* **deps:** patch go-jose, grpc and zip for open Dependabot alerts ([#380](https://github.com/BlackForgeHQ/embookshelf/issues/380)) ([d6d7dde](https://github.com/BlackForgeHQ/embookshelf/commit/d6d7dde6e46555255a1486d245e49b7164ef3207))

## [0.1.2](https://github.com/BlackForgeHQ/embookshelf/compare/embookshelf-converter-v0.1.1...embookshelf-converter-v0.1.2) (2026-08-16)


### Features

* **converter:** PDF gate — classify before converting, refuse scanned/mixed/sparse loudly with a machine-readable class ([#347](https://github.com/BlackForgeHQ/embookshelf/issues/347)) ([2684eb6](https://github.com/BlackForgeHQ/embookshelf/commit/2684eb6deb492d1266677e13c0d6cb71f5dc0eeb))
* **converter:** PDF gate v2 after probing — classed refusals for engine-refused verdicts, measured sparse-output gate ([#347](https://github.com/BlackForgeHQ/embookshelf/issues/347)) ([44b8861](https://github.com/BlackForgeHQ/embookshelf/commit/44b8861f0560847f96106ac977c4428cbe8ca1ea))

## [0.1.1](https://github.com/BlackForgeHQ/embookshelf/compare/embookshelf-converter-v0.1.0...embookshelf-converter-v0.1.1) (2026-08-11)


### Features

* **epub:** generate an EPUB from a PDF through the converter chain ([43f5383](https://github.com/BlackForgeHQ/embookshelf/commit/43f53834530b87b039af7df4c452b783e97186c5))
