package adminhttp

import (
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"

	"github.com/goldendime/it_project/backend/internal/admin/model"
	"github.com/goldendime/it_project/backend/pkg/web"
)

func (h Handler) setParameter(r *http.Request) (any, error) {
	in, err := web.Body[struct {
		Value string `json:"value"`
	}](r)
	if err != nil {
		return nil, err
	}

	code := chi.URLParam(r, "code")
	err = h.Service.SetParameter(r.Context(), web.UserID(r), code, in.Value)
	return map[string]string{"code": code, "value": in.Value}, err
}

func (h Handler) moveStudent(r *http.Request, studentID int64) (any, error) {
	in, err := web.Body[struct {
		GroupID int    `json:"group_id,string"`
		Reason  string `json:"reason"`
	}](r)
	if err != nil {
		return nil, err
	}

	transfer := admin.StudentTransfer{StudentID: studentID, GroupID: in.GroupID, Reason: in.Reason}
	err = h.Service.MoveStudent(r.Context(), web.UserID(r), transfer)
	return map[string]string{
		"student_id": strconv.FormatInt(studentID, 10),
		"group_id":   strconv.Itoa(in.GroupID),
	}, err
}

func (h Handler) promoteGroups(r *http.Request) (any, error) {
	in, err := web.Body[struct {
		Mapping []admin.GroupChange `json:"mapping"`
		Reason  string              `json:"reason"`
	}](r)
	if err != nil {
		return nil, err
	}

	err = h.Service.PromoteGroups(r.Context(), web.UserID(r), in.Mapping, in.Reason)
	return map[string]int{"groups": len(in.Mapping)}, err
}

func (h Handler) createSlot(r *http.Request) (any, error) {
	slot, err := web.Body[admin.Slot](r)
	if err != nil {
		return nil, err
	}

	return slot, h.Service.CreateSlot(r.Context(), web.UserID(r), slot)
}

func (h Handler) updateSlot(r *http.Request, id int64) (any, error) {
	slot, err := web.Body[admin.Slot](r)
	if err != nil {
		return nil, err
	}
	if slot.Number != 0 && slot.Number != int(id) {
		return nil, web.Invalid("slot_no")
	}

	slot.Number = int(id)
	return slot, h.Service.UpdateSlot(r.Context(), web.UserID(r), slot)
}
