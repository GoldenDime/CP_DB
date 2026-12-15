package transport

import (
	"net/http"

	"github.com/goldendime/it_project/backend/pkg/web"
)

func (s *Handler) profile(r *http.Request) (any, error) {
	return session(r).Profile, nil
}

func (s *Handler) faculties(r *http.Request) (any, error) {
	faculties, err := s.svc.Faculties(r.Context())
	if err != nil {
		return nil, err
	}

	return map[string]any{"items": faculties}, nil
}

func (s *Handler) groups(r *http.Request) (any, error) {
	facultyID, err := web.OptionalInt(r, "faculty_id")
	if err != nil {
		return nil, err
	}

	course, err := web.OptionalInt(r, "course")
	if err != nil {
		return nil, err
	}

	groups, err := s.svc.Groups(r.Context(), facultyID, course)
	if err != nil {
		return nil, err
	}

	return map[string]any{"items": groups}, nil
}

func (s *Handler) enroll(r *http.Request) (any, error) {
	in, err := web.Body[struct {
		GroupID int `json:"group_id,string"`
	}](r)
	if err != nil {
		return nil, err
	}

	return s.svc.Enroll(r.Context(), session(r).Profile, in.GroupID)
}
