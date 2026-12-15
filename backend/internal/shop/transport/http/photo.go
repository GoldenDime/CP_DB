package transport

import (
	"errors"
	"io"
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"
	model "github.com/goldendime/it_project/backend/internal/shop/model"
	"github.com/goldendime/it_project/backend/internal/shop/service"
	"github.com/goldendime/it_project/backend/pkg/web"
)

func multipartPhoto(r *http.Request, required bool) ([]byte, error) {
	if err := r.ParseMultipartForm(6 << 20); err != nil {
		var large *http.MaxBytesError
		if errors.As(err, &large) {
			return nil, model.ErrLarge
		}

		return nil, model.ErrValidation
	}

	if r.MultipartForm != nil {
		defer func() { _ = r.MultipartForm.RemoveAll() }()
	}

	f, _, err := r.FormFile("photo")
	if errors.Is(err, http.ErrMissingFile) && !required {
		return nil, nil
	}
	if err != nil {
		return nil, model.ErrValidation
	}

	defer func() { _ = f.Close() }()

	data, err := io.ReadAll(io.LimitReader(f, model.MaxPhotoSize+1))
	if len(data) > model.MaxPhotoSize {
		return nil, model.ErrLarge
	}

	return data, err
}

func (h *Handler) setPhoto(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 32)
	if err != nil {
		fail(w, model.ErrValidation)
		return
	}

	photo, err := multipartPhoto(r, true)
	if err != nil {
		fail(w, err)
		return
	}

	p, err := h.shop.UpdateProduct(r.Context(), service.UpdateProductParams{
		ActorID: web.UserID(r), ProductID: int32(id), Photo: photo,
	})
	if err != nil {
		fail(w, err)
		return
	}

	web.JSON(w, 200, product(p, 0))
}

func (h *Handler) photo(w http.ResponseWriter, r *http.Request) {
	key := chi.URLParam(r, "name")
	if key == model.DefaultPhoto {
		w.Header().Set("Content-Type", "image/svg+xml")
		_, _ = io.WriteString(w, `<svg xmlns="http://www.w3.org/2000/svg" width="160" height="100" viewBox="0 0 160 100"><rect width="160" height="100" fill="#eee"/><path d="M58 67l12-16 9 10 12-18 17 24z" fill="#a5a9ae"/></svg>`)
		return
	}

	obj, kind, err := h.shop.OpenPhoto(r.Context(), key)
	if err != nil {
		fail(w, err)
		return
	}

	defer func() { _ = obj.Close() }()

	w.Header().Set("Content-Type", kind)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = io.Copy(w, obj)
}
