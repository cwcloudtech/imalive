// Package cid handles the correlation id (x-imalive-cid header), like the
// asgi-correlation-id middleware the Python version used.
package cid

import (
	"context"
	"net/http"

	"github.com/google/uuid"
)

const Header = "x-imalive-cid"

type ctxKey struct{}

// Middleware reuses an incoming valid UUIDv4 x-imalive-cid (or generates a
// new one), stores it in the request context and echoes it in the response.
func Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := r.Header.Get(Header)
		if !isUUID4(id) {
			id = uuid.NewString()
		}
		w.Header().Set(Header, id)
		next.ServeHTTP(w, r.WithContext(With(r.Context(), id)))
	})
}

func With(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, ctxKey{}, id)
}

// Get returns the current correlation id, or a fresh UUID outside of a
// request (heartbit and monitor loops), like get_current_cid().
func Get(ctx context.Context) string {
	if ctx != nil {
		if id, ok := ctx.Value(ctxKey{}).(string); ok && id != "" {
			return id
		}
	}
	return uuid.NewString()
}

func isUUID4(v string) bool {
	u, err := uuid.Parse(v)
	return err == nil && u.Version() == 4
}
