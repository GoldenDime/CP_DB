package adminhttp

import (
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"

	"github.com/goldendime/it_project/backend/internal/admin/model"
	"github.com/goldendime/it_project/backend/pkg/web"
)

type reasonInput struct {
	Reason string `json:"reason"`
}

func (h Handler) grantRole(r *http.Request, userID int64) (any, error) {
	change := admin.RoleChange{UserID: userID, Role: chi.URLParam(r, "code")}
	err := h.Service.GrantRole(r.Context(), web.UserID(r), change)
	return map[string]string{"role": change.Role, "user_id": strconv.FormatInt(userID, 10)}, err
}

func (h Handler) revokeRole(r *http.Request, userID int64) (any, error) {
	change := admin.RoleChange{UserID: userID, Role: chi.URLParam(r, "code")}
	return nil, h.Service.RevokeRole(r.Context(), web.UserID(r), change)
}

func (h Handler) deactivate(r *http.Request, userID int64) (any, error) {
	in, err := web.Body[reasonInput](r)
	if err != nil {
		return nil, err
	}

	action := admin.UserAction{UserID: userID, Reason: in.Reason}
	err = h.Service.Deactivate(r.Context(), web.UserID(r), action)
	return map[string]string{"user_id": strconv.FormatInt(userID, 10)}, err
}

func (h Handler) anonymize(r *http.Request, userID int64) (any, error) {
	in, err := web.Body[reasonInput](r)
	if err != nil {
		return nil, err
	}

	action := admin.UserAction{UserID: userID, Reason: in.Reason}
	err = h.Service.Anonymize(r.Context(), web.UserID(r), action)
	return map[string]string{"user_id": strconv.FormatInt(userID, 10)}, err
}

func (h Handler) createTeacher(r *http.Request) (any, error) {
	in, err := web.Body[admin.NewTeacher](r)
	if err != nil {
		return nil, err
	}

	return h.Service.CreateTeacher(r.Context(), web.UserID(r), in)
}

func (h Handler) bindTeacher(r *http.Request, teacherID int64) (any, error) {
	in, err := web.Body[struct {
		UserID int64  `json:"user_id,string"`
		Reason string `json:"reason"`
	}](r)
	if err != nil {
		return nil, err
	}

	link := admin.TeacherLink{TeacherID: teacherID, UserID: in.UserID, Reason: in.Reason}
	err = h.Service.BindTeacher(r.Context(), web.UserID(r), link)
	return admin.Provisioned{UserID: in.UserID, TeacherID: teacherID}, err
}

func (h Handler) temporaryPassword(r *http.Request, teacherID int64) (any, error) {
	in, err := web.Body[reasonInput](r)
	if err != nil {
		return nil, err
	}

	action := admin.TeacherAction{TeacherID: teacherID, Reason: in.Reason}
	return h.Service.TemporaryPassword(r.Context(), web.UserID(r), action)
}
