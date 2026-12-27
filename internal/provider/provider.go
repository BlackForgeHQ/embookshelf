// SPDX-License-Identifier: AGPL-3.0-or-later

// Package provider contains external metadata sources. Each implementation
// takes a Query (title/author/isbn) and returns ranked Matches. The
// EnrichmentService fans queries out across providers concurrently and the
// UI surfaces the merged, sorted results.
package provider

import (
	"context"
	"errors"
)

// Source tags identify the origin of a match in the UI ("google_books", etc.).
type Source string

const (
	SourceGoogleBooks Source = "google_books"
	SourceOpenLibrary Source = "open_library"
	SourceAmazon      Source = "amazon"
	SourceDuckDuckGo  Source = "duckduckgo"
	SourceHardcover   Source = "hardcover"
	SourceGoodReads   Source = "goodreads"
)

// Build constructs a provider by name. Returns nil for unknown sources
// — callers (the bootstrap config in main.go) log + skip those rather
// than failing startup, so a typo doesn't crash the whole server.
func Build(name Source) Provider {
	info, ok := CatalogLookup(string(name))
	if !ok {
		return nil
	}
	client := NewResilientClient(
		string(name),
		info.RateLimit.RPS,
		info.RateLimit.Burst,
	)
	switch name {
	case SourceGoogleBooks:
		return NewGoogleBooks(client)
	case SourceOpenLibrary:
		return NewOpenLibrary(client)
	case SourceAmazon:
		return NewAmazon(client)
	case SourceDuckDuckGo:
		return NewDuckDuckGo(client)
	case SourceHardcover:
		return NewHardcover(client)
	case SourceGoodReads:
		return NewGoodReads(client)
	}
	return nil
}

// Query is the search input. Empty fields are ignored — providers compose
// whatever they need from what's populated.
type Query struct {
	Title  string
	Author string
	ISBN   string
}

// Match is a normalized book hit from any provider. Providers fill what they
// know; consumers merge and prefer higher-confidence rows.
type Match struct {
	Source      Source
	SourceID    string
	Title       string
	Authors     []string
	Description string
	Publisher   string
	Year        int
	ISBN        string
	Series      string
	Categories  []string
	Language    string
	CoverURL    string
	// Confidence is a heuristic 0-100 score — higher is a better guess at
	// being the right book. Providers score their own hits; the service
	// sorts merged results by this.
	Confidence int
}

// ErrNotAsked is returned by a provider that sent no request: it is missing
// its token, or the query holds nothing it can search by. That is neither an
// answer nor a failure, and an empty result would claim it was one.
//
// Matches may come with it. They are guesses: an address worth trying, that
// nobody has said is there. They can be shown to somebody who will look, and
// tried when there is nothing better, but the search is not over for them.
var ErrNotAsked = errors.New("provider: nothing to ask")

// Provider is the strategy interface implemented per external source.
// Search returns no matches and no error only when the source was asked and
// had none. A match returned without an error is the source's own answer; one
// returned beside ErrNotAsked is a guess.
type Provider interface {
	Name() Source
	Search(ctx context.Context, q Query) ([]Match, error)
}

// Configurable is implemented by providers that accept runtime config
// (API keys, region, language, cookie, …). The enrichment service calls
// Configure on boot with the stored JSON blob, and again whenever an
// admin writes new config via the settings UI.
//
// Providers that don't need any config simply don't implement this
// interface; the service type-asserts and skips them.
type Configurable interface {
	Configure(raw []byte) error
}

// ConfigFieldKind describes how the admin UI should render a config
// input. Providers expose their schema via ConfigSchema so the panel
// doesn't have to know each provider's shape.
type ConfigFieldKind string

const (
	ConfigFieldText     ConfigFieldKind = "text"
	ConfigFieldPassword ConfigFieldKind = "password" // displayed with a "Reveal" toggle; sent as plaintext
	ConfigFieldSelect   ConfigFieldKind = "select"
	ConfigFieldTextarea ConfigFieldKind = "textarea"
)

// ConfigField is one knob on the Settings → Providers panel.
type ConfigField struct {
	// Key matches the JSON key in the stored config blob.
	Key string
	// Label is the form label shown to admins.
	Label string
	// Kind drives the input rendering on the wire.
	Kind ConfigFieldKind
	// Placeholder is an optional hint string shown in the empty input.
	Placeholder string
	// Help is an optional inline help line rendered under the field.
	Help string
	// Options populate select-kind fields. Keys are the stored values,
	// labels are the display strings. Ignored for non-select kinds.
	Options []ConfigOption
}

type ConfigOption struct {
	Value string
	Label string
}

// SchemaProvider is implemented by providers that expose a config
// schema to the admin UI. Implementors must also implement
// Configurable — the schema is just the "what inputs to render"
// description; Configure does the actual write.
type SchemaProvider interface {
	ConfigSchema() []ConfigField
}

// SecretConfigKeys returns the config keys p declares password-kind —
// the slots encrypted at rest (ADR-0010). A provider with no schema has
// no secrets to find.
//
// Password-kind is the single declaration: it drives both how the admin
// UI renders the input and whether the value is encrypted on the way to
// the database. Splitting those into two lists is how one would drift
// out of step with the other.
func SecretConfigKeys(p Provider) []string {
	sp, ok := p.(SchemaProvider)
	if !ok {
		return nil
	}
	var out []string
	for _, f := range sp.ConfigSchema() {
		if f.Kind == ConfigFieldPassword {
			out = append(out, f.Key)
		}
	}
	return out
}

// SecretKeyLookup snapshots the password-kind keys of every built
// provider into an id → keys function, which is what the
// provider_settings repo needs to find its encryption slots without
// importing this package. A schema is fixed at compile time, so
// snapshotting once at boot loses nothing.
func SecretKeyLookup(providers []Provider) func(id string) []string {
	byID := make(map[string][]string, len(providers))
	for _, p := range providers {
		if keys := SecretConfigKeys(p); len(keys) > 0 {
			byID[string(p.Name())] = keys
		}
	}
	return func(id string) []string { return byID[id] }
}
