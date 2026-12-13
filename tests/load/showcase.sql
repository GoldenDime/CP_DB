-- Копия основного запроса чтения сервера на Go с позиционными параметрами PostgreSQL.
-- Нагрузочный профиль (profile.py) замеряет его план и время на нагрузочном наборе.
SELECT id, name, description, photo_path, price, stock, on_sale
FROM products
WHERE NOT $1::boolean OR on_sale
ORDER BY id
LIMIT $3
OFFSET $2
