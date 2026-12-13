-- Копия основного запроса чтения сервера на Go с позиционными параметрами PostgreSQL.
-- Нагрузочный профиль (profile.py) замеряет его план и время на нагрузочном наборе.
WITH page AS (
    SELECT o.*
    FROM operations o
    WHERE o.student_id = $1
      AND ($2::date IS NULL OR o.created_at >= ($2::date::timestamp AT TIME ZONE 'Europe/Moscow'))
      AND ($3::date IS NULL OR o.created_at < (($3::date + 1)::timestamp AT TIME ZONE 'Europe/Moscow'))
      AND (
          $4::text = 'all'
          OR ($4 = 'attendance' AND o.attendance_id IS NOT NULL)
          OR ($4 = 'purchase' AND o.order_id IS NOT NULL)
      )
    ORDER BY o.created_at DESC, o.id DESC
    LIMIT $5 OFFSET $6
)
SELECT
    o.id,
    o.type::text,
    (SELECT sum(amount)::bigint FROM ledger WHERE operation_id = o.id),
    o.created_at,
    o.attendance_id,
    o.order_id,
    o.original_operation_id,
    c.id,
    CASE o.type
        WHEN 'attendance_award' THEN format('Посещение: %s, %s, %s-я пара', s.name, to_char(l.lesson_date, 'DD.MM'), l.slot_no)
        WHEN 'attendance_reversal' THEN format('Исправление отметки: %s, %s', s.name, to_char(l.lesson_date, 'DD.MM'))
        WHEN 'order_purchase' THEN format('Покупка: %s, код %s', p.name, ord.pickup_code)
        WHEN 'order_cancel' THEN format('Отмена заказа: %s, код %s', p.name, ord.pickup_code)
        ELSE format('Возврат: %s, код %s', p.name, ord.pickup_code)
    END,
    CASE c.type
        WHEN 'attendance_reversal' THEN 'отметка исправлена'
        WHEN 'order_cancel' THEN 'заказ отменён'
        WHEN 'order_refund' THEN 'товар возвращён'
    END
FROM page o
LEFT JOIN operations c ON c.original_operation_id = o.id
LEFT JOIN attendances a ON a.id = o.attendance_id
LEFT JOIN lessons l ON l.id = a.lesson_id
LEFT JOIN subjects s ON s.id = l.subject_id
LEFT JOIN orders ord ON ord.id = o.order_id
LEFT JOIN products p ON p.id = ord.product_id
ORDER BY o.created_at DESC, o.id DESC
