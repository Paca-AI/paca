package handler

import (
	"net/http"

	"github.com/go-chi/chi/v5"
)

// ListReviews handles GET …/change-requests/:number/reviews.
func (h *GitHandler) ListReviews(w http.ResponseWriter, r *http.Request) {
	sc, ok := h.scope(w, r)
	if !ok {
		return
	}
	out, err := h.ops.ListReviews(r.Context(), sc, chi.URLParam(r, "number"), r.URL.Query().Get("cursor"))
	h.respond(w, r, out, err)
}
