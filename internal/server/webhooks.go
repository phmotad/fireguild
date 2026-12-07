package server

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/phmotad/fireguild/internal/gitevents"
)

// webhook receives a git provider's webhook (POST /webhooks/{org}/{provider}).
// It is not behind OAuth: the provider proves itself with the webhook's
// secret. Unknown organizations and providers without a webhook answer the
// same 404, so the route does not reveal which organizations exist.
func (h *Hub) webhook(w http.ResponseWriter, r *http.Request) {
	org, provider := r.PathValue("org"), r.PathValue("provider")
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, gitevents.MaxBody))
	if err != nil {
		http.Error(w, "body too large", http.StatusRequestEntityTooLarge)
		return
	}
	rec, err := h.Git.Receive(r.Context(), org, provider, r.Header, body)
	switch {
	case errors.Is(err, gitevents.ErrNotFound):
		http.Error(w, "no webhook here", http.StatusNotFound)
		return
	case errors.Is(err, gitevents.ErrSignature):
		h.Logger.Warn("git webhook with a wrong secret", "org", org, "provider", provider, "remote", r.RemoteAddr)
		http.Error(w, "signature does not match", http.StatusUnauthorized)
		return
	case errors.Is(err, gitevents.ErrInvalid):
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	case err != nil:
		h.Logger.Error("git webhook not stored", "org", org, "provider", provider, "err", err)
		http.Error(w, "not stored", http.StatusInternalServerError)
		return
	}
	if rec.Status == "queued" {
		h.Logger.Info("merged pull request queued", "org", org, "provider", provider, "delivery", rec.Delivery)
	}
	w.Header().Set("Content-Type", "application/json")
	if rec.Status == "queued" {
		w.WriteHeader(http.StatusAccepted)
	}
	json.NewEncoder(w).Encode(rec)
}
