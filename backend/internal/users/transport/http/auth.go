package transport

import (
	"net/http"

	"github.com/goldendime/it_project/backend/internal/users/model"
	"github.com/goldendime/it_project/backend/pkg/web"
)

func (s *Handler) consent(*http.Request) (any, error) {
	return s.svc.Consent(), nil
}

func (s *Handler) requestCode(purpose string) web.Action {
	return func(r *http.Request) (any, error) {
		in, err := web.Body[users.CodeRequest](r)
		if err != nil {
			return nil, err
		}

		return s.svc.RequestCode(r.Context(), purpose, in)
	}
}

func (s *Handler) register(r *http.Request) (any, error) {
	in, err := web.Body[users.Registration](r)
	if err != nil {
		return nil, err
	}

	return s.svc.Register(r.Context(), in)
}

func (s *Handler) resetPassword(r *http.Request) (any, error) {
	in, err := web.Body[users.Reset](r)
	if err != nil {
		return nil, err
	}

	return nil, s.svc.Reset(r.Context(), in)
}

func (s *Handler) login(r *http.Request) (any, error) {
	in, err := web.Body[users.Credentials](r)
	if err != nil {
		return nil, err
	}

	return s.svc.Login(r.Context(), in, s.remoteKey(r))
}

func (s *Handler) logout(r *http.Request) (any, error) {
	return nil, s.svc.Logout(r.Context(), token(r))
}

func (s *Handler) onboarding(r *http.Request) (any, error) {
	consent := s.svc.Consent()
	return map[string]any{
		"consent_version":      consent.Version,
		"consent_text":         consent.Text,
		"must_change_password": session(r).Pending,
	}, nil
}

func (s *Handler) finishOnboarding(r *http.Request) (any, error) {
	in, err := web.Body[users.Onboarding](r)
	if err != nil {
		return nil, err
	}

	return s.svc.Onboard(r.Context(), web.UserID(r), token(r), in)
}
