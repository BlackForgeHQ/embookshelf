// SPDX-License-Identifier: AGPL-3.0-or-later

package handler

import (
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/blackforge/embookshelf/internal/model"
	"github.com/blackforge/embookshelf/internal/provider"
)

// A search by title for a book with the wrong ISBN: the user clears the field,
// and the search must not put the stored one back.
func TestEnrichQueryTakesAClearedFieldAsCleared(t *testing.T) {
	book := model.Book{Title: "Dune", Author: "Frank Herbert", ISBN: "9780000000000"}
	for target, want := range map[string]provider.Query{
		"/enrich":                               {Title: "Dune", Author: "Frank Herbert", ISBN: "9780000000000"},
		"/enrich?title=Dune+Messiah":            {Title: "Dune Messiah", Author: "Frank Herbert", ISBN: "9780000000000"},
		"/enrich?title=Dune&author=&isbn=%20":   {Title: "Dune"},
		"/enrich?title=&author=&isbn=044101359": {ISBN: "044101359"},
	} {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest("GET", target, nil)
		if got := enrichQuery(c, book); got != want {
			t.Errorf("%s searches by %+v, want %+v", target, got, want)
		}
	}
}
