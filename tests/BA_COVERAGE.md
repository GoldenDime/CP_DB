# Матрица покрытия BA-кейсов ИС «Баллы МАИ»

Матрица составлена по BA-REG-01—BA-E2E-03 из программы приёмки ([docs/backend-acceptance.md в IT_project](https://github.com/GoldenDime/IT_project/blob/main/docs/backend-acceptance.md)). Сценарии, уже проверяемые
Go- и DB-тестами, повторно не реализовывались в pytest без необходимости.
Для одного BA-кейса могут быть указаны проверки разных уровней: сервисный тест
проверяет бизнес-правило, а API-тест — его доступность через HTTP-контракт.

## 1. Регистрация, доступ и выбор группы

| BA-кейс | Покрытие | Что проверяется |
|---|---|---|
| BA-REG-01 | `tests/test_demo_api.py::test_ft1_ft5_registration_and_group`; `TestFT1SR01CodeBudgetConcurrentRegistrationAndRollback` | Разрешённый домен, письмо с OTP, актуальное согласие, регистрация одной учётной записи, авторизация и переход к выбору группы. |
| BA-REG-02 | `tests/test_demo_api.py::test_ba_reg_02_reject_invalid_domain` | Недопустимый домен отклоняется до отправки кода; учётная запись не создаётся. |
| BA-REG-03 | `TestFT1SR01CodeBudgetConcurrentRegistrationAndRollback` | Повторная регистрация на занятую почту отклоняется уже при запросе OTP; письмо не отправляется и вторая учётная запись не создаётся. Отдельный pytest-дубль не добавлялся. |
| BA-REG-04 | `tests/test_demo_api.py::test_ba_reg_04_teacher_temporary_password_and_onboarding`; `TestSR07ParallelLoginRevokedByResetDeactivateOnboardingAndReissue` | Создание преподавателя и связь с GUID, временный пароль, запрет доступа к расписанию до onboarding, смена пароля и принятие согласия. |
| BA-ACC-01 | `tests/test_demo_api.py::test_ba_acc_01_role_matrix_and_no_role_user`; `TestFT2FT5FT9SessionProfileAdminAndGroup` | Матрица student, teacher, shop, student+shop, admin и пользователя без роли; запрещённые разделы возвращают отказ. |
| BA-GRP-01 | `tests/test_demo_api.py::test_ft1_ft5_registration_and_group`; `TestFT2FT5FT9SessionProfileAdminAndGroup` | Справочники факультетов/групп, выбор группы только из списка, создание профиля с нулевым балансом, запрет повторного выбора; до зачисления закрыты студенческие операции, незачисленный пользователь не появляется в ведомости группы. |

## 2. Расписание и посещаемость

| BA-кейс | Покрытие | Что проверяется |
|---|---|---|
| BA-ATT-01 | `tests/test_demo_api.py::test_ft12_ft13_teacher_history`; `TestFT13_FT15_AdminTimeAndHistoricalGroup` | Преподаватель видит свои занятия и ведомости; чужое занятие и ведомость недоступны. |
| BA-ATT-02 | `tests/test_demo_api.py::test_ba_e2e_01_new_student_registration_to_attendance_points`; `TestBP7_BP8_BP9_BP22_AttendanceAndReconciliation` | Полный состав ведомости обязателен, пропуск одного участника отклоняется, статусы сохраняются без частичного изменения. |
| BA-ATT-03 | `TestFT13_FT15_AdminTimeAndHistoricalGroup` | Отказ до начала пары, разрешение с момента начала и до последней наносекунды календарного дня, запрет после полуночи. |
| BA-ATT-04 | `tests/test_demo_api.py::test_ba_e2e_01_new_student_registration_to_attendance_points`; `TestBP7_BP8_BP9_BP22_AttendanceAndReconciliation` | Повторная отправка ведомости не создаёт второе начисление; сохраняется одна отметка на студента и занятие. |
| BA-ATT-05 | `tests/test_demo_api.py::test_ba_e2e_01_new_student_registration_to_attendance_points`; `TestBP7_BP8_BP9_BP22_AttendanceAndReconciliation` | Исправление присутствия на пропуск компенсирует исходное начисление; повторное присутствие создаёт новое начисление по действующей ставке, история не переписывается. |
| BA-ATT-06 | `tests/test_demo_api.py::test_ba_att_06_admin_late_correction_is_audited`; `TestFT13_FT15_AdminTimeAndHistoricalGroup` | Преподаватель не исправляет закрытую ведомость; администратор исправляет с причиной; аудит содержит исполнителя, время и причину без персональных значений. |

## 3. Баллы и баланс

| BA-кейс | Покрытие | Что проверяется |
|---|---|---|
| BA-PTS-01 | `TestBP1_BP19_BP22_PostingRequiresMatchingSource`; `TestBP7_BP8_BP9_BP22_AttendanceAndReconciliation` | Движение баллов возможно только от допустимого источника посещения; произвольное движение и самоначисление запрещены. |
| BA-PTS-02 | `tests/test_demo_api.py::test_ba_adm_01_assign_role_update_parameter_and_audit`; `tests/test_demo_api.py::test_ba_e2e_01_new_student_registration_to_attendance_points`; `TestFT4FT10AdminParametersSlotsPromotionAndTeacherLink` | П-1 меняется администратором с 1 на 2, новая ставка применяется к новым начислениям, прежнее движение остаётся прежним; изменение отражается в аудите. |
| BA-PTS-03 | `tests/test_demo_api.py::test_bp22_full_reversal_can_create_debt` | Полная компенсация уже потраченного начисления создаёт отрицательный баланс; покупка блокируется без частичного списания; новое начисление погашает задолженность. |
| BA-PTS-04 | `tests/test_demo_api.py::test_ba_pts_04_no_student_to_student_transfer_endpoint`; `TestBP1_BP19_BP22_PostingRequiresMatchingSource` | Перевод баллов не доступен через API и недопустим как тип учётного движения; балансы обоих студентов не меняются. |

## 4. Каталог, покупки и заказы

| BA-кейс | Покрытие | Что проверяется |
|---|---|---|
| BA-SHOP-01 | `tests/test_demo_api.py::test_bp14_product_crud_and_stale_stock_rejection`; `tests/test_demo_api.py::test_ba_shop_03_reject_insufficient_stock_and_off_sale` | Создание/изменение товара, контроль версии остатка, товар с нулевым остатком виден как недоступный, товар вне продажи скрыт, студент не может менять каталог. |
| BA-SHOP-02 | `tests/test_demo_api.py::test_ba_shop_02_purchase_at_exact_balance_and_full_issue`; `TestBP12ConcurrentPurchaseAndReturn` | Покупка при балансе, равном цене, списывает баллы и остаток; формируется код; сотрудник находит и выдаёт заказ. |
| BA-SHOP-03 | `tests/test_demo_api.py::test_ba_shop_03_reject_insufficient_stock_and_off_sale` | Отказ при недостатке баллов, нулевом остатке и снятии с продажи; баланс, остаток и список заказов не получают частичных изменений. |
| BA-SHOP-04 | `tests/test_demo_api.py::test_bp14_product_crud_and_stale_stock_rejection`; `TestFT17CatalogAndFT18PriceConfirmation` | Подтверждение по устаревшей цене отклоняется; новая цена принимается для новой покупки; цена исторического заказа сохраняется. |
| BA-SHOP-05 | `TestBP12ConcurrentPurchaseAndReturn`; `tests/test_demo_api.py::test_k4_purchase_issue_return` | Два разных студента одновременно конкурируют за последний экземпляр: успешен только один; второй получает отказ без списания; повтор ключа не создаёт второй заказ. |
| BA-ORD-01 | `tests/test_demo_api.py::test_k4_purchase_issue_return`; `tests/test_demo_api.py::test_ba_adm_01_assign_role_update_parameter_and_audit`; `TestBP12ConcurrentPurchaseAndReturn` | По коду находится заказ и владелец; неверный код не найден; повторная выдача не меняет ревизию; собственный заказ нельзя выдать. |
| BA-ORD-02 | `tests/test_demo_api.py::test_bp10_bp11_bp12_bp15_bp17_purchase_cancel_refunds_once` | Владелец отменяет свой невыданный заказ; чужой заказ и выданный заказ отменить нельзя; возврат баллов/остатка однократный. |
| BA-ORD-03 | `tests/test_demo_api.py::test_ba_shop_02_purchase_at_exact_balance_and_full_issue`; `tests/test_demo_api.py::test_k4_purchase_issue_return`; `TestBAORD03ORD04InclusiveP3Boundary` | Возврат выданного товара возможен ровно до границы П-3 включительно; возврат не зависит от того, снят ли товар с продажи после покупки; история и исходная цена сохранены. |
| BA-ORD-04 | `tests/test_demo_api.py::test_ba_ord_04_expired_return_is_rejected`; `TestBAORD03ORD04InclusiveP3Boundary` | После истечения срока возврат отклоняется; баланс, товарный остаток и статус заказа не меняются. Проверяется 15-й день после 14-дневного срока. |
| BA-ORD-05 | `tests/test_demo_api.py::test_k4_purchase_issue_return`; `TestFT17CatalogAndFT18PriceConfirmation` | Студент видит свои заказы в состояниях «отменён» и «выдан» с исходной ценой; чужие заказы не попадают в список и не открываются по ID. |

## 5. Администрирование и сквозные сценарии

| BA-кейс | Покрытие | Что проверяется |
|---|---|---|
| BA-ADM-01 | `tests/test_demo_api.py::test_ba_adm_01_assign_role_update_parameter_and_audit`; `test_history_dml_is_not_granted[audit_log]`; `test_audit_filters_personal_values_and_records_changed_fields` | Назначение роли shop и фактический доступ; запись целевого пользователя, роли, администратора и времени; смена П-1 1→2 с old/new, исполнителем и временем; запрет изменения/удаления аудита. |
| BA-E2E-01 | `tests/test_demo_api.py::test_ba_e2e_01_new_student_registration_to_attendance_points`; связанные Go-тесты регистрации, группы и посещаемости | Регистрация → выбор группы → появление в ведомости → отметка → начисление → история; повторная отправка и коррекция без перезаписи движений. API-сценарий требует занятия текущего дня в окне отметки. |
| BA-E2E-02 | `tests/test_demo_api.py::test_ba_shop_02_purchase_at_exact_balance_and_full_issue`; `tests/test_demo_api.py::test_k4_purchase_issue_return` | Витрина → покупка → списание баллов и остатка → поиск по коду → сверка владельца → выдача → история заказа. |
| BA-E2E-03 | `tests/test_demo_api.py::test_bp10_bp11_bp12_bp15_bp17_purchase_cancel_refunds_once`; `tests/test_demo_api.py::test_k4_purchase_issue_return`; `TestBP12ConcurrentPurchaseAndReturn` | Оформление заказа → отмена до выдачи или возврат после выдачи → восстановление баланса и остатка → сохранение истории; повторные несовместимые действия не выполняются. |

## 6. Гарантии на уровне PostgreSQL

Правила, которые обеспечивает сама СУБД (ограничения, права, триггеры), проверяются в `db/tests/test_db_rules.py` отдельно от Go и API: запрещённая запись должна падать с конкретным SQLSTATE и именем ограничения.

| Правило / требование ТЗ | Тест | Механизм БД |
|---|---|---|
| БП-19 | `test_ledger_student_matches_operation_composite_fk`, `test_committed_operation_cannot_receive_new_ledger` | Составной FK ledger → operations(id, student_id), триггер `ledger_apply` |
| БП-3 | `test_bp3_role_rights_are_fixed_reference_data` | У `mai_app` нет INSERT, UPDATE, DELETE, TRUNCATE на `roles`, `CHECK (code IN …)` |
| БП-6 | `test_bp6_points_require_student_record` | FK balances, operations, ledger → students; движение ledger только по операции того же студента |
| БП-8 | `test_unique_attendance`, `test_attendance_historical_group_fk` | UNIQUE(lesson_id, student_id), составной FK attendances → lesson_groups |
| БП-11, БП-12 | `test_product_constraints`, `test_bp12_failed_purchase_leaves_no_trace`, `test_bp12_concurrency_demo_shows_anomaly_and_its_prevention` | `CHECK (stock >= 0)`, атомарность транзакции вместе с аудитом, `SELECT … FOR UPDATE`, 40001 |
| БП-13 | `test_bp13_pickup_code_is_unique_and_unambiguous` | UNIQUE и CHECK формата `pickup_code` |
| БП-15, БП-17 | `test_bp15_bp17_order_event_happens_once`, `test_order_creation_time_and_revision_projection` | UNIQUE(order_id, event_type), UNIQUE(order_id, revision), одна покупка на заказ, одна компенсация (отмена или возврат) на покупку. Атомарность возврата баллов и остатка — в API-тесте BA-ORD-02 |
| БП-21 | `test_bp21_audit_records_operation_type`, `test_audit_action_must_match_stored_values`, `test_audit_filters_personal_values_and_records_changed_fields`, `test_audit_failure_rolls_back_business_dml` | Триггер `audit_row`, столбец `action` из TG_OP с CHECK, неизменяемость журнала |
| БП-22 | `test_one_compensation_per_original`, `test_bp22_compensation_must_reference_original`, `test_signed_balance_supports_full_compensation` | UNIQUE original_operation_id, CHECK основания операции, отрицательный баланс |
| БП-23 | `test_ledger_projection_commits_and_rolls_back_with_posting`, `test_concurrent_postings_keep_projection_equal_to_ledger` | Проекция `balances` через `ledger_apply` |
| ТЗ 3: MATERIALIZED VIEW с обновлением | `test_attendance_matview_refreshes_by_function` | `mv_attendance_by_group_month`, `refresh_attendance_by_group_month()` (SECURITY DEFINER, CONCURRENTLY) |
| ТЗ 3, 8: отчёты на контрольных данных | `db/tests/reports_check.py`, `tests/load/report-fixture.sql` | Отчёты 01–04 и `semester_report` сверяются построчно |
| ТЗ 7: отчёты, фильтр, сортировка, пагинация в API | `TestAdminReportsMaterializedRefreshAndAuditAction`, `tests/test_demo_api.py::test_reports_matview_refresh_and_audit_action_filter` | Чтение матпредставления и функций отчётов ролью `mai_app` |

## 7. Команды запуска

```bash
# Python API- и Compose-проверки
python -m pytest -q tests

# PostgreSQL: ограничения, транзакции, аудит и 4 аналитических отчёта
python db/tests/run.py

# Go-сервисные проверки, включая тест границы П-3
cd backend && go test ./...
```

HTTP-тесты работают только с отдельным локальным demo Compose-стендом и Mailpit.
Тест `test_ba_e2e_01_new_student_registration_to_attendance_points` пропускается,
если в seed-расписании нет занятия текущего дня, доступного для отметки в данный момент.
