"""Демонстрация транзакций и конкурентного доступа на одной строке товара.

Сценарии (их можно запустить все или по одному):
  rollback      — составная операция падает на второй строке, откатывается всё,
                  включая записи аудита, которые успел сделать триггер;
  lost_update   — аномалия: два подключения читают остаток 1 и оба продают товар;
  for_update    — защита блокировкой строки SELECT ... FOR UPDATE, как в покупке на Go;
  serializable  — конфликт в REPEATABLE READ: ошибка 40001 и повтор транзакции.

Запуск на стенде (нужен пакет psycopg из db/tests/requirements.txt):
  python3 db/demo/concurrency.py --dsn "postgresql://mai_app:<пароль>@127.0.0.1:5432/mai_points"
  python3 db/demo/concurrency.py --dsn ... lost_update for_update

Скрипт работает с отдельными товарами «Демо: ...» (on_sale = false, в витрине их нет)
и каждый раз ставит им остаток заново. Заказы и баллы не создаются.
Те же шаги можно повторить руками в двух окнах psql: SQL печатается на экран.
"""
import argparse
import os
import threading

import psycopg

DEMO_PRODUCT = 'Демо: последняя кружка'
EMPTY_PRODUCT = 'Демо: закончившийся значок'


def connect(dsn):
    # Каждое подключение — отдельный «пользователь» системы.
    connection = psycopg.connect(dsn, autocommit=True)
    connection.execute('SET search_path = mai')
    connection.execute("SET lock_timeout = '10s'")
    return connection


def prepare(dsn, name, stock):
    """Создаёт демо-товар при первом запуске и ставит ему остаток."""
    with connect(dsn) as connection:
        row = connection.execute('SELECT id FROM products WHERE name = %s', (name,)).fetchone()
        if row is None:
            row = connection.execute(
                'INSERT INTO products(name, price, stock, on_sale) VALUES (%s, 5, %s, false) RETURNING id',
                (name, stock)).fetchone()
        connection.execute('UPDATE products SET stock = %s WHERE id = %s', (stock, row[0]))
        return row[0]


def stock_of(dsn, product):
    with connect(dsn) as connection:
        return connection.execute('SELECT stock FROM products WHERE id = %s', (product,)).fetchone()[0]


def say(who, text):
    print(f'  [{who}] {text}', flush=True)


# ---------------------------------------------------------------------
# 1. Атомарность: всё или ничего
# ---------------------------------------------------------------------

def rollback(dsn):
    print('\n== rollback: заказ из двух товаров, второго нет в наличии')
    mug = prepare(dsn, DEMO_PRODUCT, 1)
    badge = prepare(dsn, EMPTY_PRODUCT, 0)
    with connect(dsn) as connection:
        audit_before = connection.execute('SELECT count(*) FROM audit_log').fetchone()[0]
        try:
            with connection.transaction():
                connection.execute('UPDATE products SET stock = stock - 1 WHERE id = %s', (mug,))
                say('A', 'UPDATE products SET stock = stock - 1  -- кружка: 1 -> 0, триггер пишет аудит')
                connection.execute('UPDATE products SET stock = stock - 1 WHERE id = %s', (badge,))
                say('A', 'UPDATE products SET stock = stock - 1  -- значок: 0 -> -1')
        except psycopg.errors.CheckViolation as error:
            say('A', f'ошибка {error.sqlstate} ({error.diag.constraint_name}), транзакция откатилась')
        audit_after = connection.execute('SELECT count(*) FROM audit_log').fetchone()[0]
    result = {'mug_stock': stock_of(dsn, mug), 'audit_added': audit_after - audit_before}
    say('итог', f'остаток кружки {result["mug_stock"]} (был 1), новых записей аудита {result["audit_added"]}')
    return result


# ---------------------------------------------------------------------
# 2–3. Потерянное обновление и его предотвращение
# ---------------------------------------------------------------------

def sell(dsn, product, who, lock, read_done, other_read_done, order, results):
    """Покупка последней единицы: прочитать остаток, проверить, записать новый.

    lock=False — обычный SELECT, lock=True — SELECT ... FOR UPDATE.
    События read_done/other_read_done и order задают порядок шагов так,
    чтобы аномалия воспроизводилась каждый раз, а не случайно.
    """
    with connect(dsn) as connection:
        with connection.transaction():
            sql = 'SELECT stock FROM products WHERE id = %s' + (' FOR UPDATE' if lock else '')
            if lock and who == 'B':
                say(who, sql + '  -- ждёт, пока A не завершит транзакцию')
            stock = connection.execute(sql, (product,)).fetchone()[0]
            say(who, f'{sql}  -> остаток {stock}')
            read_done.set()
            if not lock:
                # без блокировки оба читают до чьей-либо записи
                other_read_done.wait()
            order.wait()
            if stock < 1:
                say(who, 'товара нет: out_of_stock, покупка отклонена')
                results[who] = False
                return
            connection.execute('UPDATE products SET stock = %s WHERE id = %s', (stock - 1, product))
            say(who, f'UPDATE products SET stock = {stock - 1}  -- продано')
        say(who, 'COMMIT')
        results[who] = True


def race(dsn, lock):
    product = prepare(dsn, DEMO_PRODUCT, 1)
    a_read, b_read, a_go, b_go = (threading.Event() for _ in range(4))
    results = {}
    a = threading.Thread(target=sell, args=(dsn, product, 'A', lock, a_read, b_read, a_go, results))
    b = threading.Thread(target=sell, args=(dsn, product, 'B', lock, b_read, a_read, b_go, results))
    a.start()
    a_read.wait()          # A прочитал (и при lock=True заблокировал строку)
    b.start()
    if not lock:
        b_read.wait()      # B тоже прочитал старый остаток
    a_go.set()
    a.join()               # A записал и зафиксировал
    b_go.set()
    b.join()
    sold = sum(results.values())
    stock = stock_of(dsn, product)
    say('итог', f'было 1, продано {sold}, остаток {stock}')
    return {'sold': sold, 'stock': stock}


def lost_update(dsn):
    print('\n== lost_update: READ COMMITTED без блокировки строки')
    return race(dsn, lock=False)


def for_update(dsn):
    print('\n== for_update: SELECT ... FOR UPDATE (так покупает сервер на Go)')
    return race(dsn, lock=True)


# ---------------------------------------------------------------------
# 4. Конфликт транзакций в REPEATABLE READ и его обработка
# ---------------------------------------------------------------------

def serializable(dsn):
    print('\n== serializable: REPEATABLE READ, конфликт и повтор')
    product = prepare(dsn, DEMO_PRODUCT, 1)
    with connect(dsn) as a, connect(dsn) as b:
        a.execute('BEGIN ISOLATION LEVEL REPEATABLE READ')
        b.execute('BEGIN ISOLATION LEVEL REPEATABLE READ')
        say('A', 'остаток ' + str(a.execute('SELECT stock FROM products WHERE id = %s', (product,)).fetchone()[0]))
        say('B', 'остаток ' + str(b.execute('SELECT stock FROM products WHERE id = %s', (product,)).fetchone()[0]))
        a.execute('UPDATE products SET stock = stock - 1 WHERE id = %s', (product,))
        a.execute('COMMIT')
        say('A', 'UPDATE ... stock - 1; COMMIT')
        attempts = 1
        try:
            b.execute('UPDATE products SET stock = stock - 1 WHERE id = %s', (product,))
            b.execute('COMMIT')
            conflict = None
        except psycopg.errors.SerializationFailure as error:
            conflict = error.sqlstate
            b.execute('ROLLBACK')
            say('B', f'ошибка {error.sqlstate}: строку изменила другая транзакция, ROLLBACK и повтор')
            # Повтор: новый снимок данных, бизнес-проверка остатка.
            attempts += 1
            b.execute('BEGIN ISOLATION LEVEL REPEATABLE READ')
            stock = b.execute('SELECT stock FROM products WHERE id = %s', (product,)).fetchone()[0]
            say('B', f'повтор: остаток {stock}' + (', товара нет: out_of_stock' if stock < 1 else ''))
            b.execute('ROLLBACK')
    stock = stock_of(dsn, product)
    say('итог', f'остаток {stock}, конфликт {conflict}, попыток у B {attempts}')
    return {'stock': stock, 'conflict': conflict, 'attempts': attempts}


SCENARIOS = {'rollback': rollback, 'lost_update': lost_update,
             'for_update': for_update, 'serializable': serializable}


def main():
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument('--dsn', default=os.getenv('DEMO_DSN', ''), help='строка подключения роли mai_app')
    parser.add_argument('scenario', nargs='*', help='имена сценариев: ' + ', '.join(SCENARIOS) + '; по умолчанию все')
    args = parser.parse_args()
    unknown = set(args.scenario) - SCENARIOS.keys()
    if unknown:
        parser.error('неизвестный сценарий: ' + ', '.join(sorted(unknown)))
    for name in args.scenario or SCENARIOS:
        SCENARIOS[name](args.dsn)


if __name__ == '__main__':
    main()
