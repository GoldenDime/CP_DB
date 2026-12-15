# Автоматизированные тесты

Тесты разделены по уровню, чтобы не запускать изменения в рабочей БД и не смешивать
проверки SQL-схемы с приёмкой HTTP API.

## 1. Ограничения БД, транзакции и аналитика

Нужны Docker с Compose и Python 3.9+.

```bash
python -m venv .venv
.venv/bin/pip install -r db/tests/requirements.txt
.venv/bin/python db/tests/run.py
```

Временный PostgreSQL 16 создаётся с уникальным именем контейнера и случайным
локальным портом. Runner применяет все миграции, справочные и демо-данные, затем
запускает pytest. После завершения контейнер удаляется. Текущая БД разработчика
или демонстрационный Compose-проект не используются.

Набор проверяет внешние ключи, уникальность, CHECK-ограничения, роли и привилегии, бизнес-правила БП-3, 6, 8, 11–13, 15, 17, 21–23 на уровне СУБД, тип операции в аудите, материализованное представление и его пересчёт, сценарии конкурентного доступа из `db/demo/concurrency.py`,
права приложения на историю, аудит, идемпотентность, проекцию баланса, конкурентные
проводки и откат при ошибках. Перед pytest `db/tests/run.py` выполняет четыре SQL-отчёта
на отдельном контрольном наборе из `db/tests/analytics-fixture.sql` и сверяет все строки с
заранее заданными результатами из `db/tests/reports_check.py`.

## 2. API и бизнес-сценарии

Для API-тестов требуется отдельный локальный стенд, поднятый из корня репозитория.
Не используйте общий или рабочий стенд: сценарии создают аккаунты, товары и заказы.

Пример запуска demo Compose-проекта:

```bash
export BS_DATASET=demo BS_HTTP_PORT=18083 BS_HTTPS_PORT=18443 BS_MAIL_PORT=18025
export BS_SITE_ADDRESS=localhost BS_PUBLIC_URL=https://localhost:18443
docker compose -p mai-loyalty-e2e up -d --build --wait --wait-timeout 300
```

Получите корневой сертификат Caddy и пароль демо-аккаунтов:

```bash
docker compose -p mai-loyalty-e2e exec -T proxy \
  cat /data/caddy/pki/authorities/local/root.crt > /tmp/mai-e2e-root.crt

docker compose -p mai-loyalty-e2e run --rm --no-deps \
  --entrypoint cat migrate /db-secrets/demo-password > /tmp/mai-e2e-password
```

Установите зависимости и запустите приёмку:

```bash
python -m pip install -r tests/requirements.txt
export BS_E2E_URL=https://localhost:18443
export BS_E2E_CA=/tmp/mai-e2e-root.crt
export BS_E2E_PASSWORD_FILE=/tmp/mai-e2e-password
export BS_E2E_MAIL=http://127.0.0.1:18025
python -m pytest -q tests
```

В PowerShell переменные задаются через `$env:BS_E2E_URL = 'https://localhost:18443'`
и аналогично для остальных переменных.

Когда `BS_E2E_URL` не задан, HTTP-сценарии помечаются как skipped. Compose-структура
проверяется всегда; валидация `docker compose config` также выполняется, когда CLI
Docker доступен.

## 3. Полный набор проекта

```bash
python -m pytest -q tests
python db/tests/run.py
(cd backend && go test -race ./...)
tests/run-shop.sh
tests/run-academic.sh
```

Python API-тесты покрывают BA-сценарии регистрации, onboarding преподавателя,
матрицу ролей, выбор группы, посещаемость, аудит администрирования, задолженность,
каталог, покупки, выдачу, отмену и возврат. Отдельные сервисные сценарии, которые
уже были в Go, не дублируются в pytest: они включены в матрицу `BA_COVERAGE.md`
по исходным именам Go-тестов. Там же перечислены тесты неизменяемости журнала и
аналитических отчётов PostgreSQL.

Полная трассировка всех BA-REG-01—BA-E2E-03 находится в `BA_COVERAGE.md`.
В ней также отмечены условия запуска: API-набору нужен локальный demo Compose-стенд,
а сквозной тест посещаемости использует занятие текущего дня в действующем окне
отметки и пропускается, если такой пары нет.
