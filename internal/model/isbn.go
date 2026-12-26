// SPDX-License-Identifier: AGPL-3.0-or-later

package model

import "strings"

// NormalizeISBN strips everything but the digits and the X check
// character, so "978-0-441-17271-9" and "urn:isbn:9780441172719" compare
// equal. It does not judge the length: "" means nothing usable was there.
func NormalizeISBN(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r >= '0' && r <= '9':
			return r
		case r == 'x' || r == 'X':
			return 'X'
		}
		return -1
	}, s)
}

// RouteISBN picks the column a single ISBN value belongs in: ten
// characters go to ISBN-10, everything else to the ISBN-13 slot. The
// value is kept as it was written, trimmed.
//
// Every writer that holds one ISBN and two columns asks here. They used
// to measure it themselves and disagree: one counted hyphens and dropped
// "978-0-441-17271-9", another left out the X and filed "044117271X" as
// an ISBN-13.
func RouteISBN(raw string) (isbn13, isbn10 string) {
	raw = strings.TrimSpace(raw)
	if len(NormalizeISBN(raw)) == 10 {
		return "", raw
	}
	return raw, ""
}
