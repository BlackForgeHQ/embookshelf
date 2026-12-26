// SPDX-License-Identifier: AGPL-3.0-or-later

package model

import "testing"

func TestRouteISBN(t *testing.T) {
	cases := []struct{ raw, want13, want10 string }{
		{"9780441172719", "9780441172719", ""},
		{" 978-0-441-17271-9 ", "978-0-441-17271-9", ""},
		{"0441172717", "", "0441172717"},
		{"0-441-17271-7", "", "0-441-17271-7"},
		// The check character is not a digit, and is part of the length.
		{"044117271X", "", "044117271X"},
		{"0-441-17271-x", "", "0-441-17271-x"},
		// Neither length: kept where a reader will see it, not dropped.
		{"12345", "12345", ""},
		{"", "", ""},
	}
	for _, tc := range cases {
		got13, got10 := RouteISBN(tc.raw)
		if got13 != tc.want13 || got10 != tc.want10 {
			t.Errorf("RouteISBN(%q) = (%q, %q), want (%q, %q)", tc.raw, got13, got10, tc.want13, tc.want10)
		}
	}
}
