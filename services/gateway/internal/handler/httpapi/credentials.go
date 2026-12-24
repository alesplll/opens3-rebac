package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/emptypb"
)

// Only Auth supplies the subject and expiration. No caller-supplied identity,
// policy, signing secret or lifetime is accepted by the exchange.
func (g *Gateway) credentials(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost && r.Method != http.MethodDelete {
		w.Header().Set("Allow", "POST, DELETE")
		fail(w, r, 405, "MethodNotAllowed")
		return
	}
	if r.ContentLength != 0 || r.URL.RawQuery != "" || r.Header.Values("X-User-Id") != nil || r.Header.Values("X-Grask-User-Id") != nil {
		fail(w, r, 400, "InvalidRequest")
		return
	}
	authorization := r.Header.Get("Authorization")
	token, ok := strings.CutPrefix(authorization, "Bearer ")
	if !ok || token == "" || strings.ContainsAny(token, " \t,") || len(r.Header.Values("Authorization")) != 1 {
		unauthorized(w, r)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	ctx = metadata.NewOutgoingContext(ctx, metadata.Pairs("authorization", authorization))
	identity, err := g.auth.GetIdentity(ctx, &emptypb.Empty{})
	if status.Code(err) == codes.Unauthenticated {
		unauthorized(w, r)
		return
	}
	if err != nil || !validID(identity.GetUserId()) || identity.GetExpiresAt() <= 0 {
		fail(w, r, 503, "ServiceUnavailable")
		return
	}
	now := time.Now()
	if identity.GetExpiresAt() <= now.Unix() {
		unauthorized(w, r)
		return
	}
	if r.Method == http.MethodDelete {
		g.sessions.Revoke(identity.GetUserId())
		w.WriteHeader(http.StatusNoContent)
		return
	}
	session, ok := g.sessions.Issue(identity.GetUserId(), identity.GetExpiresAt(), now)
	if !ok {
		fail(w, r, 503, "ServiceUnavailable")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(session)
}

func unauthorized(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("WWW-Authenticate", "Bearer")
	fail(w, r, 401, "InvalidToken")
}
