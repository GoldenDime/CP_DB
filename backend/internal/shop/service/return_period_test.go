package service

import (
	"testing"
	"time"

	model "github.com/goldendime/it_project/backend/internal/shop/pkg"
)

// BA-ORD-03 / BA-ORD-04: P-3 is inclusive at day 14 and expired after day 14.
func TestBAORD03ORD04InclusiveP3Boundary(t *testing.T) {
	issuedAt := time.Date(2026, time.November, 1, 12, 0, 0, 0, time.UTC)
	deadline := issuedAt.Add(14 * 24 * time.Hour)
	order := model.Order{Deadline: &deadline}

	if !withinReturnPeriod(order, issuedAt.Add(14*24*time.Hour)) {
		t.Fatal("return must be allowed exactly 14 days after issue")
	}
	if withinReturnPeriod(order, issuedAt.Add(15*24*time.Hour)) {
		t.Fatal("return must be rejected 15 days after issue")
	}
	if withinReturnPeriod(model.Order{}, issuedAt) {
		t.Fatal("return without a deadline must not be allowed")
	}
}
