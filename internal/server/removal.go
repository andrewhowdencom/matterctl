package server

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"

	"github.com/andrewhowdencom/matterctl/internal/api"
)

func addRemovalRoutes(mux *http.ServeMux, o options, logger *slog.Logger) {
	mux.HandleFunc("DELETE "+api.RemovalPath, func(w http.ResponseWriter, r *http.Request) {
		ctx, span := requestSpan(r, o, "remove-device", api.RemovalPath)
		defer span.End()
		if !sameOriginRequest(r) {
			const message = "cross-origin removal request rejected"
			span.SetAttributes(attribute.Int("http.response.status_code", http.StatusForbidden))
			span.SetStatus(codes.Error, message)
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Cache-Control", "no-store")
			w.WriteHeader(http.StatusForbidden)
			if err := json.NewEncoder(w).Encode(api.ErrorResponse{Error: message}); err != nil {
				logger.Debug("write removal rejection", "error", err)
			}
			return
		}
		id, err := api.ParseNodeID(r.PathValue("node_id"))
		var result api.RemovalResult
		switch {
		case err != nil:
			err = errors.Join(api.ErrInvalidRequest, err)
		case o.removal == nil:
			err = api.ErrUnavailable
		default:
			ctx, cancel := context.WithTimeout(ctx, api.RemovalTimeout)
			defer cancel()
			_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(api.RemovalTimeout + 5*time.Second))
			result, err = o.removal.Remove(ctx, id)
		}
		if err != nil {
			jsonResponse(w, logger, span, api.ErrorResponse{Error: err.Error()}, err)
			return
		}
		jsonResponse(w, logger, span, result, nil)
	})
}
