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

func (o Order) Last() Event { return o.Events[len(o.Events)-1] }

type Movement struct {
	ID, Actor, Student, Order, Original, Amount int64
	Kind, Key                                   string
}

type Page struct{ Number, Size int }

type Conflict struct {
	Code    string
	Details map[string]any
}

func (e *Conflict) Error() string { return e.Code }

var (
	ErrMissing    = errors.New("order_not_found")
	ErrProduct    = errors.New("product_not_found")
	ErrSelf       = errors.New("own_order")
	ErrValidation = errors.New("validation_failed")
	ErrPhoto      = errors.New("photo_bad_format")
	ErrLarge      = errors.New("payload_too_large")
)
