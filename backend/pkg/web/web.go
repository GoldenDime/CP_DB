// Package web задаёт общие правила HTTP, проверки прав и формат ошибок.
package web

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
)

type contextKey int

const (
	principalKey contextKey = iota
	requestKey
)

type principal struct {
	id      int64
	roles   []string
	student bool
}

func WithUser(r *http.Request, id int64, roles []string, student bool) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), principalKey, principal{id, roles, student}))
}

func UserID(r *http.Request) int64 {
	user, _ := r.Context().Value(principalKey).(principal)
	return user.id
}

func Require(role string, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		user, ok := r.Context().Value(principalKey).(principal)
		if !ok || user.id == 0 {
			Fail(w, 401, "unauthorized")
			return
		}

		hasRole := slices.Contains(user.roles, role) || (role == "student" && user.student)
		if role != "" && !hasRole {
			Fail(w, 403, "forbidden")
			return
		}

		next(w, r)
	}
}

func Boundary(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var id [16]byte
		_, _ = rand.Read(id[:])
		requestID := hex.EncodeToString(id[:])
		w.Header().Set("X-Request-ID", requestID)
		w.Header().Set("Cache-Control", "no-store")
		r = r.WithContext(context.WithValue(r.Context(), requestKey, requestID))
		if r.ContentLength > 1<<20 && r.Header.Get("Content-Type") != "" && !isMultipart(r) {
			Fail(w, 413, "payload_too_large")
			return
		}

		limit := int64(1 << 20)
		if isMultipart(r) {
			limit = 6 << 20
		}

		r.Body = http.MaxBytesReader(w, r.Body, limit)
		next.ServeHTTP(w, r)
	})
}

func isMultipart(r *http.Request) bool {
	return strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data")
}

func JSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if status != http.StatusNoContent {
		_ = json.NewEncoder(w).Encode(value)
	}
}

func Fail(w http.ResponseWriter, status int, code string) { Failure(w, status, code, nil) }

func Failure(w http.ResponseWriter, status int, code string, details any) {
	message := messages[code]
	if message == "" {
		message = http.StatusText(status)
	}

	JSON(w, status, map[string]any{"error": map[string]any{"code": code, "message": message, "details": details, "fields": []string{}, "request_id": w.Header().Get("X-Request-ID")}})
}

func Decode(r *http.Request, dst any) error {
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return err
	}
	if err := dec.Decode(new(any)); !errors.Is(err, io.EOF) {
		return errors.New("expected exactly one JSON value")
	}

	return nil
}
