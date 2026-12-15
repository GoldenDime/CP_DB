package shop

import (
	"errors"
	"time"
)

type Product struct {
	ID                       int32
	Name, Description, Photo string
	Price, Stock             int32
	OnSale                   bool
}

type Patch struct {
	Name, Description           *string
	Price, Stock, ExpectedStock *int32
	OnSale                      *bool
}

type Event struct {
	Status   string
	Revision int
	At       time.Time
}

type Order struct {
	ID, StudentID, PurchaseOperation      int64
	ProductID                             int32
	Code, ProductName, StudentName, Group string
	Price                                 int32
	Created                               time.Time
	Events                                []Event
	Deadline                              *time.Time
}

// Last возвращает событие с максимальной ревизией. Заказ читается вместе с историей.
func (o Order) Last() Event { return o.Events[len(o.Events)-1] }

type Page struct{ Number, Size int }

const (
	Placed       = "placed"
	Issued       = "issued"
	Cancelled    = "cancelled"
	Returned     = "returned"
	DefaultPhoto = "no-photo.png"
	MaxPhotoSize = 5 << 20
)

type PriceChanged struct{ Expected, Current int32 }

func (*PriceChanged) Error() string { return "price_changed" }

type StockConflict struct{ Current int32 }

func (*StockConflict) Error() string { return "stock_conflict" }

var (
	ErrConflict   = errors.New("idempotency_conflict")
	ErrNotOnSale  = errors.New("product_not_on_sale")
	ErrOutOfStock = errors.New("out_of_stock")
	ErrFunds      = errors.New("insufficient_points")
	ErrStatus     = errors.New("order_bad_state")
	ErrExpired    = errors.New("return_expired")
	ErrMissing    = errors.New("order_not_found")
	ErrProduct    = errors.New("product_not_found")
	ErrSelf       = errors.New("own_order")
	ErrValidation = errors.New("validation_failed")
	ErrPhoto      = errors.New("photo_bad_format")
	ErrLarge      = errors.New("payload_too_large")
)

// Catalog определяет видимость снятых с продажи товаров.
type Catalog int

const (
	AllProducts Catalog = iota
	Showcase
)
