-- name: LockProduct :one
SELECT *
FROM products
WHERE id = $1
FOR UPDATE;

-- name: CreateProduct :one
INSERT INTO products (name, description, photo_path, price, stock, on_sale)
VALUES ($1, $2, $3, $4, $5, $6)
RETURNING *;

-- name: UpdateProduct :one
UPDATE products
SET name = $2,
    description = $3,
    photo_path = $4,
    price = $5,
    stock = $6,
    on_sale = $7
WHERE id = $1
RETURNING *;

-- name: ListProducts :many
SELECT *
FROM products
WHERE NOT sqlc.arg(only_on_sale)::boolean OR on_sale
ORDER BY id
LIMIT sqlc.arg(page_size)
OFFSET sqlc.arg(page_offset);
