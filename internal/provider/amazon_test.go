// SPDX-License-Identifier: AGPL-3.0-or-later

package provider

import (
	"context"
	"errors"
	"testing"
)

// The address comes out of the ISBN and nobody has been asked, so it must not
// pass for an answer.
func TestAmazonsCoverIsAGuess(t *testing.T) {
	ms, err := NewAmazon(nil).Search(context.Background(), Query{ISBN: "9780441013593"})
	if !errors.Is(err, ErrNotAsked) {
		t.Errorf("err = %v, want ErrNotAsked", err)
	}
	if len(ms) != 1 || ms[0].CoverURL != "https://images-na.ssl-images-amazon.com/images/P/0441013597.01.LZZZZZZZ.jpg" {
		t.Errorf("matches = %+v, want the one cover address", ms)
	}
}
