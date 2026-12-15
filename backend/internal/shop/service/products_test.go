package service

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	model "github.com/goldendime/it_project/backend/internal/shop/model"
)

type unavailablePhotos struct {
	Photos
	err error
}

func (p unavailablePhotos) Save(context.Context, []byte) (string, error) { return "", p.err }

func TestFT17InvalidProductRejectedBeforeUpload(t *testing.T) {
	s := New(nil, nil, nil, time.Now)
	cases := []model.Product{{Name: "", Price: 1}, {Name: "book", Price: 0}, {Name: "book", Price: 1, Stock: -1}}
	for _, product := range cases {
		if _, err := s.CreateProduct(context.Background(), 1, product, []byte("image")); !errors.Is(err, model.ErrValidation) {
			t.Errorf("%+v: %v", product, err)
		}
	}
}

func TestSR05FailedUploadPreservesProduct(t *testing.T) {
	failure := errors.New("object store unavailable")
	s := New(nil, nil, unavailablePhotos{err: failure}, time.Now)
	_, err := s.UpdateProduct(context.Background(), UpdateProductParams{ActorID: 1, ProductID: 9, Photo: []byte("new object")})
	if !errors.Is(err, failure) {
		t.Fatal(err)
	}
}

func TestBP14ExpectedStock(t *testing.T) {
	for _, tc := range []struct {
		name            string
		stock, expected *int32
		want            int32
		err             error
	}{
		{name: "omitted", want: 2},
		{name: "explicit zero", stock: new(int32(0)), expected: new(int32(2)), want: 0},
		{name: "zero expected", stock: new(int32(1)), expected: new(int32(0)), want: 2, err: &model.StockConflict{Current: 2}},
		{name: "missing expectation", stock: new(int32(0)), want: 2, err: model.ErrValidation},
	} {
		t.Run(tc.name, func(t *testing.T) {
			product := model.Product{Name: "Test", Price: 1, Stock: 2}
			err := applyPatch(&product, model.Patch{Stock: tc.stock, ExpectedStock: tc.expected})
			if !reflect.DeepEqual(err, tc.err) || product.Stock != tc.want {
				t.Fatal(product, err)
			}
		})
	}
}

func TestBP10BP11BP22PurchaseChecks(t *testing.T) {
	product := model.Product{Price: 10, Stock: 1, OnSale: true}
	for _, balance := range []int64{-5, 0, 9} {
		if err := checkPurchase(product, 10, balance); !errors.Is(err, model.ErrFunds) {
			t.Fatal(balance, err)
		}
	}

	if err := checkPurchase(product, 10, 10); err != nil {
		t.Fatal(err)
	}

	product.Stock = 0
	if err := checkPurchase(product, 10, 0); !errors.Is(err, model.ErrOutOfStock) {
		t.Fatal(err)
	}

	product.OnSale = false
	if err := checkPurchase(product, 10, 0); !errors.Is(err, model.ErrNotOnSale) {
		t.Fatal(err)
	}
	if err := checkPurchase(product, 9, 0); !reflect.DeepEqual(err, &model.PriceChanged{Expected: 9, Current: 10}) {
		t.Fatal(err)
	}
}

type retryCatalog struct {
	Repository
	attempts int
}

func (r *retryCatalog) Transact(ctx context.Context, _ int64, fn func(context.Context, Tx) error) error {
	for range 2 {
		r.attempts++
		if err := fn(ctx, &catalogTx{attempts: r.attempts}); err != nil {
			return err
		}
	}

	return nil
}

type catalogTx struct {
	Tx
	attempts int
}

func (r *catalogTx) LockProduct(context.Context, int32) (model.Product, error) {
	return model.Product{Name: "Test", Price: 1, Stock: int32(r.attempts)}, nil
}

func (r *catalogTx) UpdateProduct(_ context.Context, p model.Product) (model.Product, error) {
	return p, nil
}

type countingPhotos struct {
	Photos
	saved int
}

func (p *countingPhotos) Save(context.Context, []byte) (string, error) {
	p.saved++
	return "product.png", nil
}

func TestBP14PhotoUploadedOnceOnRetry(t *testing.T) {
	repo := &retryCatalog{}
	photos := &countingPhotos{}
	s := New(repo, nil, photos, time.Now)
	product, err := s.UpdateProduct(t.Context(), UpdateProductParams{ActorID: 1, ProductID: 2, Photo: []byte("photo")})
	if err != nil || repo.attempts != 2 || photos.saved != 1 || product.Photo != "product.png" || product.Stock != 2 {
		t.Fatal(product, err, repo.attempts, photos.saved)
	}
}
