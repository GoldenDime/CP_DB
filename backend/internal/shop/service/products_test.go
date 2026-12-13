package service

import (
	"context"
	"errors"
	"testing"
	"time"

	model "github.com/goldendime/it_project/backend/internal/shop/pkg"
)

type unavailablePhotos struct{ err error }

func (p unavailablePhotos) Save(context.Context, []byte) (string, error) { return "", p.err }

func TestFT17InvalidProductRejectedBeforeUpload(t *testing.T) {
	s := New(nil, nil, time.Now)
	cases := []model.Product{{Name: "", Price: 1}, {Name: "book", Price: 0}, {Name: "book", Price: 1, Stock: -1}}
	for _, product := range cases {
		if _, err := s.CreateProduct(context.Background(), 1, product, []byte("image")); !errors.Is(err, model.ErrValidation) {
			t.Errorf("%+v: %v", product, err)
		}
	}
}
func TestSR05FailedUploadPreservesProduct(t *testing.T) {
	failure := errors.New("object store unavailable")
	s := New(nil, unavailablePhotos{err: failure}, time.Now)
	_, err := s.UpdateProduct(context.Background(), 1, 9, model.Patch{}, []byte("new object"))
	if !errors.Is(err, failure) {
		t.Fatal(err)
	}
}
