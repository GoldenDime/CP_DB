-- Быстрая проверка запросов чтения на демо-данных: размер БД, сверка
-- балансов с ledger и план запроса истории баллов. Нагрузку API не проверяет.
SET search_path = mai;
\timing on
ANALYZE attendances;
ANALYZE operations;
ANALYZE ledger;
ANALYZE balances;
SELECT count(*) AS movements FROM ledger;
SELECT pg_size_pretty(pg_database_size(current_database())) AS db_size;
SELECT count(*) AS balance_mismatches
  FROM balances b
 WHERE b.value <> coalesce((SELECT sum(amount) FROM ledger WHERE student_id = b.student_id), 0);
EXPLAIN (ANALYZE, BUFFERS OFF, COSTS OFF)
SELECT * FROM v_point_history WHERE student_id = (SELECT max(id) FROM students)
 ORDER BY created_at DESC, operation_id DESC LIMIT 50;
SELECT status, count(*) FROM v_orders GROUP BY status;
