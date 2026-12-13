-- Копия основного запроса чтения сервера на Go с позиционными параметрами PostgreSQL.
-- Нагрузочный профиль (profile.py) замеряет его план и время на нагрузочном наборе.
SELECT
    o.id,
    o.student_id,
    o.product_id,
    o.pickup_code,
    o.product_name,
    o.student_name,
    o.group_number,
    o.purchase_price,
    o.created_at,
    purchase.id,
    issued.occurred_at + make_interval(days => policy.value::integer) AS return_deadline,
    history.events
FROM v_orders AS o
JOIN operations AS purchase
    ON purchase.order_id = o.id AND purchase.type = 'order_purchase'
JOIN parameters AS policy
    ON policy.code = 'return_days'
LEFT JOIN order_events AS issued
    ON issued.order_id = o.id AND issued.event_type = 'issued'
CROSS JOIN LATERAL (
    SELECT jsonb_agg(
        jsonb_build_object('Status', event_type, 'Revision', revision, 'At', occurred_at)
        ORDER BY revision
    ) AS events
    FROM order_events
    WHERE order_id = o.id
) AS history
WHERE o.pickup_code = $1
