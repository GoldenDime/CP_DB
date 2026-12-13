# Демонстрация транзакций и конкурентного доступа

Сценарии для защиты (раздел 5 ТЗ). Их можно показать двумя способами: скриптом `concurrency.py` или вручную в двух окнах psql. Скрипт также запускается автоматически в `db/tests/run.py` (тест `test_bp12_concurrency_demo_shows_anomaly_and_its_prevention`), поэтому результат воспроизводим.

## Что показывается

1. **rollback** — составная операция меняет две строки товаров. На второй строке срабатывает `CHECK (stock >= 0)`, транзакция откатывается целиком: первый товар не изменился, записей аудита, которые успел сделать триггер, тоже нет.
2. **lost_update** — аномалия «потерянное обновление». Два подключения в READ COMMITTED читают остаток 1, оба записывают 0. Продано 2 единицы при одной на складе.
3. **for_update** — защита, которую использует покупка на Go: `SELECT ... FOR UPDATE`. Второе подключение ждёт COMMIT первого, читает новый остаток 0 и отказывает (`out_of_stock`).
4. **serializable** — тот же конфликт в REPEATABLE READ: вторая транзакция получает ошибку `40001`, откатывается и повторяется. Сервер на Go делает так же: `Within` повторяет транзакцию при `40001` и `40P01`.

Почему в приложении выбрана блокировка строки, а не SERIALIZABLE: конфликт локален (одна строка товара и одна строка баланса), порядок блокировок фиксирован, ожидание дешевле отката и повтора. `CHECK (stock >= 0)` остаётся последним рубежом.

## Запуск скриптом

Нужен Python 3 и `psycopg` (`pip install -r db/tests/requirements.txt`).

```sh
python3 db/demo/concurrency.py --dsn "postgresql://mai_app:<пароль>@127.0.0.1:<порт>/mai_points"
python3 db/demo/concurrency.py --dsn "..." lost_update for_update
```

Скрипт создаёт товары «Демо: последняя кружка» и «Демо: закончившийся значок» (не в продаже) и перед каждым сценарием ставит им остаток заново.

## Вручную в двух окнах psql на стенде

Откройте два терминала и в каждом подключитесь к БД стенда под ролью приложения:

```sh
docker compose -p mai-loyalty-check exec db psql -U postgres -d mai_points
```

```sql
SET ROLE mai_app;
SET search_path = mai;
```

Подготовка (в любом окне):

```sql
INSERT INTO products(name, price, stock, on_sale) VALUES ('Демо: ручной тест', 5, 1, false);
-- перед каждым сценарием
UPDATE products SET stock = 1 WHERE name = 'Демо: ручной тест';
```

**Потерянное обновление.** Выполняйте строки по очереди, A — первое окно, B — второе.

```sql
-- A
BEGIN; SELECT stock FROM products WHERE name = 'Демо: ручной тест';   -- 1
-- B
BEGIN; SELECT stock FROM products WHERE name = 'Демо: ручной тест';   -- 1
-- A: «остаток был 1, значит продаём и пишем 0»
UPDATE products SET stock = 0 WHERE name = 'Демо: ручной тест'; COMMIT;
-- B: делает то же по своему чтению
UPDATE products SET stock = 0 WHERE name = 'Демо: ручной тест'; COMMIT;
-- две продажи, остаток 0: одно обновление потеряно
```

**Блокировка строки.**

```sql
-- A
BEGIN; SELECT stock FROM products WHERE name = 'Демо: ручной тест' FOR UPDATE;   -- 1
-- B: команда зависает, пока A не завершит транзакцию
BEGIN; SELECT stock FROM products WHERE name = 'Демо: ручной тест' FOR UPDATE;
-- A
UPDATE products SET stock = 0 WHERE name = 'Демо: ручной тест'; COMMIT;
-- B получает 0: товара нет, покупку отклоняем
ROLLBACK;
```

**Конфликт в REPEATABLE READ.**

```sql
-- A
BEGIN ISOLATION LEVEL REPEATABLE READ; SELECT stock FROM products WHERE name = 'Демо: ручной тест';
-- B
BEGIN ISOLATION LEVEL REPEATABLE READ; SELECT stock FROM products WHERE name = 'Демо: ручной тест';
-- A
UPDATE products SET stock = stock - 1 WHERE name = 'Демо: ручной тест'; COMMIT;
-- B: ERROR: could not serialize access due to concurrent update (SQLSTATE 40001)
UPDATE products SET stock = stock - 1 WHERE name = 'Демо: ручной тест';
ROLLBACK;   -- затем повтор транзакции: новый снимок покажет остаток 0
```

**Откат составной операции.**

```sql
UPDATE products SET stock = 1 WHERE name = 'Демо: ручной тест';
BEGIN;
UPDATE products SET stock = stock - 1 WHERE name = 'Демо: ручной тест';   -- 1 -> 0
UPDATE products SET stock = stock - 1 WHERE name = 'Демо: ручной тест';   -- ERROR: CHECK stock >= 0
ROLLBACK;
SELECT stock FROM products WHERE name = 'Демо: ручной тест';             -- снова 1
```

## Материализованное представление

```sql
SELECT group_number, month, rate_pct, refreshed_at FROM mv_attendance_by_group_month ORDER BY month, group_number;
SELECT refresh_attendance_by_group_month();   -- пересчёт, возвращает время
```

Через API: `GET /api/v1/admin/reports/attendance-monthly` и `POST /api/v1/admin/reports/attendance-monthly/refresh` под администратором. Worker пересчитывает представление после ежечасной сверки балансов.
