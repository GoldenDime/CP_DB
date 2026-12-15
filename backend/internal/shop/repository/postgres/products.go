package postgres

import (
	"context"
	"errors"
	"fmt"

	model "github.com/goldendime/it_project/backend/internal/shop/model"
	"github.com/jackc/pgx/v5"
)

func scanProduct(row pgx.Row) (model.Product, error) {
	var p model.Product
	err := row.Scan(&p.ID, &p.Name, &p.Description, &p.Photo, &p.Price, &p.Stock, &p.OnSale)
	if errors.Is(err, pgx.ErrNoRows) {
		return model.Product{}, model.ErrProduct
	}
	if err != nil {
		return model.Product{}, fmt.Errorf("scan product: %w", err)
	}

	return p, nil
}

// Products читает страницу каталога в постоянном порядке по идентификатору.
func (r *Repository) Products(ctx context.Context, catalog model.Catalog, page model.Page) ([]model.Product, error) {
	const query = `
		SELECT
		    id, name, description, photo_path, price, stock, on_sale
		FROM products
		WHERE NOT $1::boolean OR on_sale
		ORDER BY id
		LIMIT $2 OFFSET $3
	`
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()

	rows, err := r.pool.Query(ctx, query, catalog == model.Showcase, page.Size, (page.Number-1)*page.Size)
	if err != nil {
		return nil, fmt.Errorf("list products: %w", err)
	}

	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (model.Product, error) { return scanProduct(row) })
}

// LockProduct удерживает строку до завершения покупки или изменения каталога.
func (t *transaction) LockProduct(ctx context.Context, id int32) (model.Product, error) {
	const query = `
		SELECT
		    id, name, description, photo_path, price, stock, on_sale
		FROM products
		WHERE id = $1
		FOR UPDATE
	`
	return scanProduct(t.tx.QueryRow(ctx, query, id))
}

// CreateProduct возвращает товар с выданным базой идентификатором.
func (t *transaction) CreateProduct(ctx context.Context, p model.Product) (model.Product, error) {
	const query = `
		INSERT INTO products (name, description, photo_path, price, stock, on_sale)
		VALUES ($1, $2, $3, $4, $5, $6)
		RETURNING id, name, description, photo_path, price, stock, on_sale
	`
	return scanProduct(t.tx.QueryRow(ctx, query, p.Name, p.Description, p.Photo, p.Price, p.Stock, p.OnSale))
}

// UpdateProduct сохраняет ранее заблокированную карточку товара.
func (t *transaction) UpdateProduct(ctx context.Context, p model.Product) (model.Product, error) {
	const query = `
		UPDATE products
		SET
		    name = $2,
		    description = $3,
		    photo_path = $4,
		    price = $5,
		    stock = $6,
		    on_sale = $7
		WHERE id = $1
		RETURNING id, name, description, photo_path, price, stock, on_sale
	`
	return scanProduct(t.tx.QueryRow(ctx, query, p.ID, p.Name, p.Description, p.Photo, p.Price, p.Stock, p.OnSale))
}
