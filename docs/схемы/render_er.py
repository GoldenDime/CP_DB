# coding: utf-8
"""Render the reviewed schema as Chen and tabular ER diagrams.

Requires Pillow and psycopg[binary]. DATABASE_URL points to a migrated PostgreSQL.
Sources are db/migrations and the two ER descriptions.
PNG and SVG are generated from the installed migration schema
in this directory. Coordinates are deterministic; no external layout engine.
"""
import html
import math
import os
from pathlib import Path

import psycopg
from PIL import Image, ImageDraw, ImageFont

ROOT = Path(__file__).resolve().parent
NAMES = {
    'parameters': 'Параметр', 'users': 'Пользователь', 'roles': 'Роль',
    'user_roles': 'Роли пользователя', 'audit_log': 'Запись журнала',
    'faculties': 'Факультет', 'groups': 'Группа', 'students': 'Студент',
    'balances': 'Баланс', 'teachers': 'Преподаватель', 'subjects': 'Предмет',
    'time_slots': 'Пара', 'lessons': 'Занятие', 'lesson_groups': 'Группа на занятии',
    'attendances': 'Посещение', 'products': 'Товар', 'orders': 'Заказ',
    'order_events': 'Событие заказа', 'operations': 'Операция баллов',
    'ledger': 'Движение баллов', 'sessions': 'Сессия', 'auth_codes': 'Почтовый код',
}
COLORS = {'access': '#d6e4f5', 'university': '#deefd7', 'points': '#fce6c8'}
ACCESS = {'parameters', 'users', 'roles', 'user_roles', 'audit_log', 'sessions', 'auth_codes'}
POINTS = {'balances', 'products', 'orders', 'order_events', 'operations', 'ledger'}
FONT_DIRS = [Path('/System/Library/Fonts/Supplemental'), Path('/usr/share/fonts/truetype/dejavu')]


def font(size, bold=False):
    candidates = ['Arial Bold.ttf', 'DejaVuSans-Bold.ttf'] if bold else ['Arial.ttf', 'DejaVuSans.ttf']
    for directory in FONT_DIRS:
        for candidate in candidates:
            if (directory / candidate).exists():
                return ImageFont.truetype(str(directory / candidate), size)
    raise RuntimeError('Install Arial or DejaVu Sans with Cyrillic support')


class Canvas:
    def __init__(self, width, height):
        self.width, self.height = width, height
        self.image = Image.new('RGB', (width, height), 'white')
        self.draw = ImageDraw.Draw(self.image)
        self.svg = [f'<svg xmlns="http://www.w3.org/2000/svg" width="{width}" height="{height}" viewBox="0 0 {width} {height}">', '<rect width="100%" height="100%" fill="white"/>']

    def line(self, points, color='#66717d', width=2):
        self.draw.line(points, fill=color, width=width)
        coords = ' '.join(f'{x},{y}' for x, y in points)
        self.svg.append(f'<polyline points="{coords}" fill="none" stroke="{color}" stroke-width="{width}"/>')

    def box(self, x, y, width, height, fill='white', stroke='#52616e'):
        self.draw.rectangle((x, y, x + width, y + height), fill=fill, outline=stroke, width=2)
        self.svg.append(f'<rect x="{x}" y="{y}" width="{width}" height="{height}" fill="{fill}" stroke="{stroke}" stroke-width="2"/>')

    def ellipse(self, x, y, width, height, fill='white', stroke='#777777'):
        self.draw.ellipse((x, y, x + width, y + height), fill=fill, outline=stroke, width=2)
        self.svg.append(f'<ellipse cx="{x+width/2}" cy="{y+height/2}" rx="{width/2}" ry="{height/2}" fill="{fill}" stroke="{stroke}" stroke-width="2"/>')

    def polygon(self, points, fill, stroke):
        self.draw.polygon(points, fill=fill, outline=stroke, width=2)
        coords = ' '.join(f'{x},{y}' for x, y in points)
        self.svg.append(f'<polygon points="{coords}" fill="{fill}" stroke="{stroke}" stroke-width="2"/>')

    def text(self, x, y, text, size=24, bold=False, color='#182638', center=False, underline=False):
        face = font(size, bold)
        width = self.draw.textlength(text, font=face)
        if center:
            x -= width / 2
        self.draw.text((x, y), text, font=face, fill=color, anchor='lt')
        weight = 'bold' if bold else 'normal'
        decoration = 'underline' if underline else 'none'
        self.svg.append(f'<text x="{x}" y="{y}" font-family="Arial,DejaVu Sans,sans-serif" font-size="{size}" font-weight="{weight}" text-decoration="{decoration}" dominant-baseline="text-before-edge" fill="{color}">{html.escape(text)}</text>')
        if underline:
            self.line([(x, y + size + 2), (x + width, y + size + 2)], color, 1)

    def save(self, basename):
        self.image.save(ROOT / (basename + '.png'), optimize=True)
        (ROOT / (basename + '.svg')).write_text('\n'.join(self.svg + ['</svg>']), encoding='utf-8')


def schema(connection):
    tables = {}
    unique_keys = {}
    for table, name, data_type, user_type, nullable, default, identity, length in connection.execute("""
        SELECT table_name,column_name,data_type,udt_name,is_nullable,column_default,is_identity,character_maximum_length
          FROM information_schema.columns WHERE table_schema='mai' AND table_name NOT IN ('goose_db_version', 'installation')
           AND table_name IN (SELECT tablename FROM pg_tables WHERE schemaname='mai')
         ORDER BY table_name,ordinal_position
    """):
        if data_type == 'USER-DEFINED':
            data_type = user_type
        elif data_type == 'character varying':
            data_type = f'varchar({length})'
        elif data_type == 'character':
            data_type = f'char({length})'
        elif data_type == 'timestamp with time zone':
            data_type = 'timestamptz'
        elif data_type == 'time without time zone':
            data_type = 'time'
        tables.setdefault(table, []).append(dict(name=name, type=data_type, nullable=nullable == 'YES', pk=False, fk=False, uq=False))
    relations = []
    for table, kind, columns, target, target_columns in connection.execute("""
        SELECT rel.relname,c.contype,
               ARRAY(SELECT a.attname FROM unnest(c.conkey) WITH ORDINALITY k(attnum,n)
                      JOIN pg_attribute a ON a.attrelid=c.conrelid AND a.attnum=k.attnum ORDER BY k.n),
               target.relname,
               ARRAY(SELECT a.attname FROM unnest(c.confkey) WITH ORDINALITY k(attnum,n)
                      JOIN pg_attribute a ON a.attrelid=c.confrelid AND a.attnum=k.attnum ORDER BY k.n)
          FROM pg_constraint c JOIN pg_class rel ON rel.oid=c.conrelid
          JOIN pg_namespace ns ON ns.oid=rel.relnamespace LEFT JOIN pg_class target ON target.oid=c.confrelid
         WHERE ns.nspname='mai' AND rel.relname NOT IN ('goose_db_version', 'installation') AND c.contype IN ('p','f','u') ORDER BY rel.relname,c.conname
    """):
        if kind in ('p', 'u'):
            unique_keys.setdefault(table, []).append(set(columns))
        for field in tables[table]:
            if field['name'] in columns:
                field[{'p': 'pk', 'f': 'fk', 'u': 'uq'}[kind]] = True
        if kind == 'f':
            relations.append((table, columns, target, target_columns))
    relations = [(child, columns, parent, target_columns,
                  set(columns) in unique_keys.get(child, []))
                 for child, columns, parent, target_columns in relations]
    return tables, relations


def color(table):
    return COLORS['access' if table in ACCESS else 'points' if table in POINTS else 'university']


POSITIONS = {
    'parameters': (0, 0), 'roles': (0, 1), 'user_roles': (0, 2), 'users': (0, 3), 'audit_log': (0, 4),
    'faculties': (1, 0), 'groups': (1, 1), 'students': (1, 2), 'balances': (1, 3), 'sessions': (1, 4),
    'subjects': (2, 0), 'time_slots': (2, 1), 'teachers': (2, 2), 'lessons': (2, 3), 'lesson_groups': (2, 4),
    'attendances': (3, 0), 'operations': (3, 1), 'ledger': (3, 2), 'orders': (3, 3), 'order_events': (3, 4),
    'products': (4, 3), 'auth_codes': (4, 4),
}


def tabular(tables, relations):
    canvas = Canvas(6200, 3800)
    canvas.text(70, 45, 'ER-диаграмма МВП 0 v2.1 — PostgreSQL, табличная нотация', 48, True)
    canvas.text(70, 118, '22 таблицы · PostgreSQL 16 · auth_codes, created_at и creation_xid из миграций', 27, color='#5c6670')
    width, pitch_x, pitch_y, top = 940, 1230, 620, 220
    row_height, header = 31, 62
    boxes = {table: (65 + col * pitch_x, top + row * pitch_y) for table, (col, row) in POSITIONS.items()}
    def port(table, column, side):
        x, y = boxes[table]
        index = next(i for i, f in enumerate(tables[table]) if f['name'] == column)
        return x + (width if side == 1 else 0), y + header + 12 + index * row_height + 12
    for index, (child, columns, parent, parent_columns, unique) in enumerate(relations):
        child_col, child_row = POSITIONS[child]
        parent_col, parent_row = POSITIONS[parent]
        side = 1 if child_col <= parent_col else -1
        start = port(child, columns[0], side)
        end = port(parent, parent_columns[0], -side if child_col != parent_col else side)
        # Vertical routes live in the column gutters; horizontal routes in row gutters.
        start_lane = start[0] + side * (34 + (index % 7) * 20)
        end_side = -side if child_col != parent_col else side
        end_lane = end[0] + end_side * (34 + (index % 7) * 20)
        route_y = top + min(child_row, parent_row) * pitch_y - 30 - (index % 7) * 5
        if child == parent:
            route_y = boxes[child][1] - 50
        canvas.line([start, (start_lane, start[1]), (start_lane, route_y), (end_lane, route_y), (end_lane, end[1]), end], '#6e7c89', 2)
        # Crow's foot at the referencing side. Unique FK is zero/one or exactly one.
        inward = side
        if not unique:
            for offset in (-10, 0, 10):
                canvas.line([(start[0], start[1] + offset), (start[0] + inward * 19, start[1])], '#4d5b69', 2)
        else:
            canvas.line([(start[0] + inward * 12, start[1] - 9), (start[0] + inward * 12, start[1] + 9)], '#4d5b69', 2)
        nullable = all(next(f for f in tables[child] if f['name'] == col)['nullable'] for col in columns)
        marker_x = start[0] + inward * 30
        required_child = (child, parent) in {('ledger', 'operations'), ('order_events', 'orders'),
                                             ('lesson_groups', 'lessons'), ('operations', 'orders'),
                                             ('balances', 'students')}
        if not required_child:
            canvas.ellipse(marker_x - 6, start[1] - 6, 12, 12)
        else:
            canvas.line([(marker_x, start[1]-9), (marker_x, start[1]+9)], '#4d5b69', 2)
        canvas.line([(end[0] + end_side * 12, end[1]-9), (end[0]+end_side*12, end[1]+9)], '#4d5b69', 2)
        # Nullable references may have no target; otherwise exactly one target.
        marker_x = end[0] + end_side * 27
        if nullable:
            canvas.ellipse(marker_x-6, end[1]-6, 12, 12)
        else:
            canvas.line([(marker_x, end[1]-9), (marker_x, end[1]+9)], '#4d5b69', 2)
    for table, (x, y) in boxes.items():
        fields = tables[table]
        height = header + 24 + row_height * len(fields)
        canvas.box(x, y, width, height)
        canvas.box(x, y, width, header, color(table))
        canvas.text(x + width/2, y + 14, f'{NAMES[table]} · {table}', 29, True, center=True)
        for index, field in enumerate(fields):
            field_y = y + header + 12 + index * row_height
            marks = ' '.join(label for label, key in [('PK', 'pk'), ('FK', 'fk'), ('UQ', 'uq')] if field[key])
            canvas.text(x + 12, field_y, marks, 18, True, '#8e451c')
            canvas.text(x + 130, field_y, field['name'], 24, field['pk'], underline=field['pk'])
            canvas.text(x + 520, field_y, field['type'], 23, color='#315c87')
            if field['nullable']:
                canvas.text(x + 852, field_y + 3, 'NULL', 19, color='#757575')
    x, y = boxes['products'][0], 230
    canvas.box(x, y, width, 1280, '#fafbfc', '#bcc5cf')
    canvas.text(x+30, y+30, 'Обозначения и ограничения', 32, True)
    notes = [
        'PK — первичный ключ, FK — внешний ключ', 'UQ — уникальность, NULL — поле необязательно',
        'Ключи PK подчёркнуты. Связь идёт от FK к PK.', 'Развилка — много, черта — один, кружок — ноль.',
        'Составные PK и UQ действуют на набор колонок.', '',
        'operations.type — PostgreSQL ENUM', 'attendance_award · attendance_reversal',
        'order_purchase · order_cancel · order_refund', '',
        'Основание операции — посещение или заказ.', 'Все движения операции принадлежат её студенту.',
        'Одна полная компенсация исходной операции.', 'Проведённые операции и ledger неизменяемы.', '',
        'Ключ операции уникален в контексте user_id.', 'При user_id IS NULL ключ уникален по db_user.',
        'Частичные индексы перечислены в миграциях.', '',
        'Баланс — сумма всех движений ledger.', 'Баланс может быть отрицательным.',
        'Сверка — раз в час, исправление с аудитом.', '',
        'Посещения защищены attendance_version.', 'Статус заказа — событие с max(revision).',
        'П-1 применяется сразу к новым начислениям.', '',
        'sessions — техническая таблица авторизации.', 'На диаграмме Чена она опущена.',
    ]
    for index, line in enumerate(notes):
        canvas.text(x+30, y+100+index*35, line, 24)
    canvas.text(70, 3530, 'Синий — доступ и служебное · зелёный — вуз и расписание · оранжевый — баллы и магазин', 28)
    canvas.text(70, 3590, 'Суммы, основания и переходы проверяют сервисы Go. Физические FK, CHECK и UNIQUE заданы в 0001_schema.sql.', 26)
    canvas.text(70, 3650, 'Бизнес-сценарии и блокировки — в Go. В 0002_functions.sql — технические аудит, история и проекция.', 26)
    canvas.save('4. Конструирование - 02 - ER МВП 0 табличная - 2026-11-12')


# Logical relationships of Chen's notation. Min/max cardinality is explicit.
CHEN_RELATIONS = [
    ('users', 'roles', 'имеет роль', '0..N', '0..M'),
    ('users', 'audit_log', 'изменяет', '0..1', '0..N'),
    ('users', 'teachers', 'связан', '0..1', '0..1'),
    ('users', 'students', 'является', '1', '0..1'),
    ('faculties', 'groups', 'включает', '1', '0..N'),
    ('groups', 'students', 'учится в', '1', '0..N'),
    ('students', 'balances', 'имеет баланс', '1', '1'),
    ('teachers', 'lessons', 'ведёт', '1', '0..N'),
    ('subjects', 'lessons', 'по предмету', '1', '0..N'),
    ('time_slots', 'lessons', 'в слоте', '1', '0..N'),
    ('lessons', 'lesson_groups', 'содержит', '1', '1..N'),
    ('groups', 'lesson_groups', 'участвует', '1', '0..N'),
    ('lesson_groups', 'attendances', 'отмечается', '1', '0..N'),
    ('students', 'attendances', 'посещает', '1', '0..N'),
    ('students', 'orders', 'оформляет', '1', '0..N'),
    ('products', 'orders', 'товар заказа', '1', '0..N'),
    ('orders', 'order_events', 'имеет событие', '1', '1..N'),
    ('users', 'order_events', 'выполняет', '1', '0..N'),
    ('attendances', 'operations', 'основание', '0..1', '0..N'),
    ('orders', 'operations', 'основание', '0..1', '1..N'),
    ('students', 'operations', 'получатель', '1', '0..N'),
    ('users', 'operations', 'исполнитель', '0..1', '0..N'),
    ('operations', 'ledger', 'содержит', '1', '1..N'),
    ('students', 'ledger', 'движение счёта', '1', '0..N'),
    ('operations', 'operations', 'компенсирует', '0..1', '0..1'),
]


def chen(tables):
    canvas = Canvas(6200, 3800)
    canvas.text(70, 45, 'ER-диаграмма МВП 0 v2.1 — нотация Чена', 48, True)
    canvas.text(70, 118, '22 таблицы из миграций · 15.11.2026 · мощности связей и технические ограничения', 27, color='#5c6670')
    # Reuse the tabular grid so the two diagrams have a recognisable domain layout.
    active = {name: position for name, position in POSITIONS.items() if name not in ('sessions', 'user_roles')}
    centers = {name: (65+col*1230+470, 220+row*620+255) for name, (col,row) in active.items()}
    port_counts = {}
    for left, right, _, _, _ in CHEN_RELATIONS:
        side = 1 if active[left][0] <= active[right][0] else -1
        end_side = -side if active[left][0] != active[right][0] else side
        for key in [(left, side), (right, end_side)]:
            port_counts[key] = port_counts.get(key, 0) + 1
    port_used = {}
    used_diamonds = []

    def node_port(name, side):
        key = (name, side)
        index = port_used.get(key, 0)
        port_used[key] = index + 1
        count = port_counts[key]
        offset = (index - (count-1)/2) * 23
        x, y = centers[name]
        return (x + side*210, y + offset)

    def free_diamond(x, y, horizontal=False, span=None):
        candidates = [(x, y)]
        if horizontal and span:
            lo, hi = sorted(span)
            candidates = [(candidate, y+offset) for offset in (0, -85, 85)
                          for candidate in (x, lo+(hi-lo)*0.25, lo+(hi-lo)*0.75)]
        else:
            candidates += [(x, y+offset) for offset in (-100, 100, -200, 200)]
        for candidate_x, candidate_y in candidates:
            if all(abs(candidate_x-old_x) > 240 or abs(candidate_y-old_y) > 80
                   for old_x, old_y in used_diamonds):
                used_diamonds.append((candidate_x, candidate_y))
                return candidate_x, candidate_y
        raise RuntimeError('No clear position for a Chen relationship label')

    for index, (left, right, label, left_card, right_card) in enumerate(CHEN_RELATIONS):
        x1,y1 = centers[left]
        x2,y2 = centers[right]
        c1,r1 = active[left]
        c2,r2 = active[right]
        side = 1 if c1 <= c2 else -1
        start = node_port(left, side)
        end_side = -side if c1 != c2 else side
        end = node_port(right, end_side)
        lane1 = x1+side*(535+(index%4)*24)
        lane2 = x2+end_side*(535+(index%4)*24)
        route_y = 220+min(r1,r2)*620+55
        if left == right:
            route_y = y1-200
            lane1, lane2 = x1+610, x1+400
            end=(x1+100,y1-70)
        mid = (lane1+lane2)/2
        if abs(lane1-lane2) < 300:
            # Same-column relationships use a diamond halfway down the gutter.
            diamond_x,diamond_y = free_diamond(lane1,(y1+y2)/2)
            canvas.line([start,(lane1,start[1]),(lane1,diamond_y-32)])
            canvas.line([(lane1,diamond_y+32),(lane1,end[1]),end])
        else:
            diamond_x,diamond_y = free_diamond(mid,route_y,True,(lane1,lane2))
            if lane1 < lane2:
                before, after = diamond_x-110, diamond_x+110
            else:
                before, after = diamond_x+110, diamond_x-110
            canvas.line([start,(lane1,start[1]),(lane1,diamond_y),(before,diamond_y)])
            canvas.line([(after,diamond_y),(lane2,diamond_y),(lane2,end[1]),end])
        canvas.polygon([(diamond_x-110,diamond_y),(diamond_x,diamond_y-32),
                        (diamond_x+110,diamond_y),(diamond_x,diamond_y+32)], '#fff4dd','#c08014')
        canvas.text(diamond_x,diamond_y-11,label,20,center=True,color='#714a13')
        canvas.text(start[0]+side*48,start[1]-9,left_card,18,True,'#ba2737',center=True)
        canvas.text(end[0]+end_side*48,end[1]-9,right_card,18,True,'#ba2737',center=True)
    for name, (cx,cy) in centers.items():
        fields = [f for f in tables[name] if not f['fk'] or f['pk']]
        # Logical references are shown as relationships, not duplicated as FK attributes.
        if name == 'operations':
            fields = [f for f in fields if f['name'] != 'original_operation_id']
        rows = math.ceil(len(fields)/3)
        for index, field in enumerate(fields):
            col = index%3
            row = index//3
            ax=cx-330+col*330
            ay=cy+130+row*70
            canvas.line([(cx,cy+70),(ax,ay+23)], '#9a9a9a',1)
            label=field['name']+(' ?' if field['nullable'] else '')
            canvas.ellipse(ax-156,ay,312,48)
            text_size = 20 if len(label)<23 else 17
            canvas.text(ax,ay+12,label,text_size,center=True,underline=field['pk'])
        if name == 'lesson_groups':
            canvas.box(cx-210,cy-70,420,140,'#e8efff','#2157a0')
            canvas.polygon([(cx-195,cy),(cx,cy-37),(cx+195,cy),(cx,cy+37)], '#fff4dd','#c08014')
            canvas.text(cx,cy-12,NAMES[name],24,True,center=True)
        else:
            canvas.box(cx-210,cy-70,420,140,'#e8efff','#2157a0')
            canvas.text(cx,cy-14,NAMES[name],29,True,center=True)
    x,y=5045,230
    canvas.box(x,y,940,1340,'#fafbfc','#bcc5cf')
    canvas.text(x+30,y+30,'Обозначения',34,True)
    notes=[
        'Прямоугольник — сущность.', 'Ромб — связь.', 'Овал — атрибут, ключ подчёркнут.',
        '? — необязательный атрибут.', '1 — ровно один, 0..1 — необязательно.',
        '0..N — ноль или много, 1..N — один или много.', '',
        'Число у сущности показывает, сколько её', 'экземпляров связано с одним экземпляром', 'сущности на другом конце связи.', '',
        'Группа на занятии — ассоциативная сущность.', 'Связь «имеет роль» хранит assigned_at.',
        'Её физическая таблица — user_roles.', '',
        'У операции ровно одно основание.', 'Тип операции определяет вид основания.',
        'Операция и все движения — одному студенту.', 'Компенсация полностью обращает оригинал.',
        'История сохраняется, баланс — сумма ledger.', '',
        'db_user сохраняет PostgreSQL-логин.', 'Пользователь приложения может отсутствовать.',
        'Сессии показаны на табличной диаграмме.', '',
        'Защита изменений посещаемости — ревизия.', 'Порядок событий заказа — revision.',
        'П-1 действует сразу после сохранения.', 'Новые источники добавляются миграциями.',
    ]
    for index,line in enumerate(notes):
        canvas.text(x+30,y+108+index*38,line,25)
    canvas.box(65,3440,6030,260,'#fafbfc','#bcc5cf')
    canvas.text(95,3470,'Проведение операций',30,True)
    canvas.text(95,3530,'Начисление и покупка создают исходную операцию. Отмена и возврат создают отдельную компенсирующую операцию со ссылкой на оригинал.',26)
    canvas.text(95,3580,'Все изменения фиксируются одной транзакцией. Балансы блокируются до записи движений. Воркер сверяет проекцию с ledger раз в час.',26)
    canvas.text(95,3630,'Точные типы, внешние ключи, составные ограничения и технические таблицы приведены в табличной ER и SQL-миграциях.',26)
    canvas.save('4. Конструирование - 01 - ER МВП 0 Чен - 2026-11-16')


def main():
    with psycopg.connect(os.environ['DATABASE_URL']) as connection:
        tables, relations = schema(connection)
    assert set(tables) == set(POSITIONS), 'Update the diagram layout for new tables'
    tabular(tables, relations)
    # The Chen diagram is drawn by render_mvp0.py in the notation of the earlier versions.
    # chen(tables)
    print('Generated both ER diagrams as PNG and editable SVG')


if __name__ == '__main__':
    main()
