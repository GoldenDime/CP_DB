"""Сборка индивидуальной пояснительной записки (ГОСТ 7.32-2017) из Markdown.

Запуск: python3 docs/tools/build_note_docx.py "docs/персональные пз/<имя>.md" "docs/персональные пз/<имя>.docx" [pages.json]
pages.json: закладка заголовка -> номер страницы (второй проход по PDF из LibreOffice),
"__total__" — число страниц. Без pages.json в содержании стоят заглушки 0000.

Разметка источника:
  # РЕФЕРАТ, # ВВЕДЕНИЕ, # ЗАКЛЮЧЕНИЕ, # СПИСОК ..., # ПРИЛОЖЕНИЕ А — структурные элементы;
  # 1 Текст — раздел, ## 1.1 Текст — подраздел;
  "- " — элемент перечисления, "| ... |" — строки таблицы, "Таблица N — ..." — название таблицы,
  "Рисунок N — ..." — подпись рисунка (рисунки в файл не вставляются, указывается имя файла).
"""
import json
import re
import sys

from docx import Document
from docx.enum.table import WD_TABLE_ALIGNMENT
from docx.enum.text import WD_ALIGN_PARAGRAPH, WD_LINE_SPACING, WD_TAB_ALIGNMENT, WD_TAB_LEADER
from docx.oxml import OxmlElement
from docx.oxml.ns import qn
from docx.shared import Cm, Pt, RGBColor

SRC, OUT = sys.argv[1], sys.argv[2]
PAGES = json.load(open(sys.argv[3], encoding="utf-8")) if len(sys.argv) > 3 and sys.argv[3] != "-" else {}

FONT = "Times New Roman"
SIZE = Pt(14)
TABLE_SIZE = Pt(12)
INDENT = Cm(1.25)

# Титульный лист: ФИО и группа — заполнители
TITLE = [
    "Министерство науки и высшего образования Российской Федерации",
    "Федеральное государственное бюджетное образовательное учреждение высшего образования",
    "«МОСКОВСКИЙ АВИАЦИОННЫЙ ИНСТИТУТ",
    "(национальный исследовательский университет)»",
    "(МАИ)",
]
DOC_TITLE = "ПОЯСНИТЕЛЬНАЯ ЗАПИСКА"
DOC_SUB = "к курсовой работе по дисциплине «Базы данных»"
TOPIC = "на тему «Балльная система мотивации студентов»"
SIGN = [
    "Выполнил студент группы [номер группы]",
    "____________________ [ФИО]",
    "Руководитель",
    "____________________ [ФИО]",
]
CITY = "Москва 2026"

doc = Document()
st = doc.styles["Normal"]
st.font.name = FONT
st.font.size = SIZE
st.element.rPr.rFonts.set(qn("w:eastAsia"), FONT)
pf = st.paragraph_format
pf.line_spacing_rule = WD_LINE_SPACING.ONE_POINT_FIVE
pf.space_before = Pt(0)
pf.space_after = Pt(0)
pf.first_line_indent = INDENT
pf.alignment = WD_ALIGN_PARAGRAPH.JUSTIFY
pf.widow_control = True

for name in ("Heading 1", "Heading 2"):
    h = doc.styles[name]
    h.font.name = FONT
    h.font.size = SIZE
    h.font.bold = True
    h.font.italic = False
    h.font.color.rgb = RGBColor(0, 0, 0)
    rfonts = h.element.get_or_add_rPr().find(qn("w:rFonts"))
    if rfonts is None:
        rfonts = OxmlElement("w:rFonts")
        h.element.get_or_add_rPr().append(rfonts)
    for a in ("w:ascii", "w:hAnsi", "w:eastAsia", "w:cs"):
        rfonts.set(qn(a), FONT)
    for a in ("w:asciiTheme", "w:hAnsiTheme", "w:eastAsiaTheme", "w:cstheme"):
        if rfonts.get(qn(a)) is not None:
            del rfonts.attrib[qn(a)]
    p = h.paragraph_format
    p.first_line_indent = INDENT
    p.alignment = WD_ALIGN_PARAGRAPH.LEFT
    p.line_spacing_rule = WD_LINE_SPACING.ONE_POINT_FIVE
    p.space_before = Pt(12)
    p.space_after = Pt(12)
    p.keep_with_next = True

sec = doc.sections[0]
sec.page_height, sec.page_width = Cm(29.7), Cm(21.0)
sec.left_margin, sec.right_margin = Cm(3.0), Cm(1.5)
sec.top_margin, sec.bottom_margin = Cm(2.0), Cm(2.0)
sec.footer_distance = Cm(1.0)
sec.different_first_page_header_footer = True


def add_field(par, instr, cached=""):
    """Поле Word: begin / instr / separate / кэшированное значение / end."""
    for kind, payload in (("begin", None), ("instr", instr), ("separate", None), ("text", cached), ("end", None)):
        r = par.add_run()
        if kind == "instr":
            it = OxmlElement("w:instrText")
            it.set(qn("xml:space"), "preserve")
            it.text = payload
            r._r.append(it)
        elif kind == "text":
            r.text = payload
        else:
            fc = OxmlElement("w:fldChar")
            fc.set(qn("w:fldCharType"), kind)
            r._r.append(fc)


fp = sec.footer.paragraphs[0]
fp.alignment = WD_ALIGN_PARAGRAPH.CENTER
fp.paragraph_format.first_line_indent = Cm(0)
add_field(fp, "PAGE", "2")


def para(text="", bold=False, align=None, indent=None, page_break=False, keep=False, single=False, size=None):
    p = doc.add_paragraph()
    if text:
        r = p.add_run(text)
        r.bold = bold
        if size:
            r.font.size = size
    f = p.paragraph_format
    if align is not None:
        f.alignment = align
    if indent is not None:
        f.first_line_indent = indent
    if page_break:
        f.page_break_before = True
    if keep:
        f.keep_with_next = True
    if single:
        f.line_spacing_rule = WD_LINE_SPACING.SINGLE
    return p


toc = []  # (уровень, текст, закладка)
bm = [0]


def bookmark(p, name):
    bm[0] += 1
    s = OxmlElement("w:bookmarkStart")
    s.set(qn("w:id"), str(bm[0]))
    s.set(qn("w:name"), name)
    e = OxmlElement("w:bookmarkEnd")
    e.set(qn("w:id"), str(bm[0]))
    p._p.insert(1 if p._p.pPr is not None else 0, s)
    p._p.append(e)


def heading(text, level, struct=False):
    p = doc.add_paragraph(style=f"Heading {level}")
    p.add_run(text)
    f = p.paragraph_format
    if struct:
        f.alignment = WD_ALIGN_PARAGRAPH.CENTER
        f.first_line_indent = Cm(0)
    if level == 1:
        f.page_break_before = True
        f.space_before = Pt(0)
    name = f"_Toc{len(toc) + 1:04d}"
    bookmark(p, name)
    toc.append((level, text, name))


# ---------- титульный лист ----------
for line in TITLE:
    para(line, align=WD_ALIGN_PARAGRAPH.CENTER, indent=Cm(0), single=True)
p = para(DOC_TITLE, bold=True, align=WD_ALIGN_PARAGRAPH.CENTER, indent=Cm(0), single=True)
p.paragraph_format.space_before = Pt(160)
for line in (DOC_SUB, TOPIC):
    p = para(line, align=WD_ALIGN_PARAGRAPH.CENTER, indent=Cm(0), single=True)
    p.paragraph_format.space_before = Pt(8)
for i, line in enumerate(SIGN):
    p = para(line, align=WD_ALIGN_PARAGRAPH.LEFT, indent=Cm(0), single=True)
    p.paragraph_format.left_indent = Cm(7.5)
    p.paragraph_format.space_before = Pt({0: 110, 2: 18}.get(i, 6))
p = para(CITY, align=WD_ALIGN_PARAGRAPH.CENTER, indent=Cm(0), single=True)
p.paragraph_format.space_before = Pt(120)

# ---------- разбор источника ----------
lines = open(SRC, encoding="utf-8").read().split("\n")
blocks = []
i = 0
while i < len(lines):
    l = lines[i].rstrip()
    if not l:
        i += 1
        continue
    if l.startswith("## "):
        blocks.append(("h2", l[3:]))
    elif l.startswith("# "):
        t = l[2:]
        blocks.append(("h1", t) if re.match(r"^\d+ ", t) else ("struct", t))
    elif l.startswith("|"):
        rows = []
        while i < len(lines) and lines[i].startswith("|"):
            cells = [c.strip() for c in lines[i].strip().strip("|").split("|")]
            if not all(re.fullmatch(r":?-{3,}:?", c) for c in cells):
                rows.append(cells)
            i += 1
        blocks.append(("table", rows))
        continue
    elif l.startswith("- "):
        blocks.append(("li", l[2:]))
    elif re.match(r"^Таблица \d+ — ", l):
        blocks.append(("tcap", l))
    elif re.match(r"^Рисунок \d+ — ", l):
        blocks.append(("fig", l))
    elif re.match(r"^\d+\. ", l):
        blocks.append(("ref", l))
    else:
        blocks.append(("p", l))
    i += 1

n_tables = sum(1 for b in blocks if b[0] == "table")
n_refs = sum(1 for b in blocks if b[0] == "ref")
n_app = sum(1 for b in blocks if b[0] == "struct" and b[1].startswith("ПРИЛОЖЕНИЕ"))
total = PAGES.get("__total__")


def nbsp(text):
    """Неразрывные пробелы в числах и между числом и единицей."""
    text = re.sub(r"(\d) (\d{3})", "\\1\u00a0\\2", text)
    return re.sub(r"(\d) (мс|стр\.|раза?|п\. п\.)", "\\1\u00a0\\2", text)


def set_cell_text(cell, text, bold=False):
    text = nbsp(text)
    cell.text = ""
    p = cell.paragraphs[0]
    r = p.add_run(text)
    r.bold = bold
    r.font.size = TABLE_SIZE
    f = p.paragraph_format
    f.first_line_indent = Cm(0)
    f.alignment = WD_ALIGN_PARAGRAPH.LEFT
    f.line_spacing_rule = WD_LINE_SPACING.SINGLE


def render_table(rows):
    """Таблица не разрывается между страницами: строки держатся вместе."""
    t = doc.add_table(rows=len(rows), cols=len(rows[0]))
    t.style = "Table Grid"
    t.alignment = WD_TABLE_ALIGNMENT.CENTER
    for r, row in enumerate(rows):
        for c, text in enumerate(row):
            set_cell_text(t.cell(r, c), text, bold=(r == 0))
    # ширина столбцов пропорциональна длине самого длинного слова и текста
    t.autofit = False
    def need(c):
        longest_word = max(len(w) for row in rows for w in row[c].split()) if any(row[c] for row in rows) else 3
        longest = max(len(row[c]) for row in rows)
        longest_word = max(len(w) for row in rows for w in nbsp(row[c]).split(" ")) if any(row[c] for row in rows) else 3
        return max(longest_word * 1.15, longest ** 0.5 * 3, 11)
    weights = [need(c) for c in range(len(rows[0]))]
    total_w = 16.5
    for c, wgt in enumerate(weights):
        width = Cm(total_w * wgt / sum(weights))
        for row in t.rows:
            row.cells[c].width = width
        t._tbl.tblGrid.findall(qn("w:gridCol"))[c].set(qn("w:w"), str(int(width.twips if hasattr(width, "twips") else width / 635)))
    for r, row in enumerate(t.rows):
        trPr = row._tr.get_or_add_trPr()
        cs = OxmlElement("w:cantSplit")
        trPr.append(cs)
        if r < len(t.rows) - 1:
            for cell in row.cells:
                for cp_ in cell.paragraphs:
                    cp_.paragraph_format.keep_with_next = True
    para("")  # отбивка после таблицы


in_appendix = False
for kind, val in blocks:
    if kind == "struct":
        in_appendix = val.startswith("ПРИЛОЖЕНИЕ")
        heading(val, 1, struct=True)
        if val == "РЕФЕРАТ":
            pass
    elif kind == "h1":
        heading(val, 1)
    elif kind == "h2":
        heading(val, 2)
    elif kind == "li":
        p = para("– " + val)
    elif kind == "tcap":
        para(val, align=WD_ALIGN_PARAGRAPH.LEFT, indent=Cm(0), keep=True)
    elif kind == "fig":
        para(val, align=WD_ALIGN_PARAGRAPH.CENTER, indent=Cm(0))
    elif kind == "table":
        render_table(val)
    elif kind == "ref":
        para(val)
    else:
        text = val
        if text.startswith("Пояснительная записка: ___ с."):
            text = text.replace("___ с.", f"{total} с." if total else "___ с.")
            text = text.replace("___ табл.", f"{n_tables} табл.").replace("___ источн.", f"{n_refs} источн.")
            text = text.replace("1 прил.", f"{n_app} прил.")
        if in_appendix and text.startswith("(справочное)"):
            para(text, align=WD_ALIGN_PARAGRAPH.CENTER, indent=Cm(0))
        elif in_appendix and text == "Состав файлов проекта, относящихся к записке":
            para(text, bold=True, align=WD_ALIGN_PARAGRAPH.CENTER, indent=Cm(0))
        else:
            para(text)

# ---------- содержание после реферата ----------
body = doc.element.body
ref_idx = None
heads = [p for p in doc.paragraphs if p.style.name.startswith("Heading")]
# содержание вставляется перед ВВЕДЕНИЕМ
intro = next(p for p in heads if p.text == "ВВЕДЕНИЕ")
cap = OxmlElement("w:p")
intro._p.addprevious(cap)
from docx.text.paragraph import Paragraph

cp = Paragraph(cap, intro._parent)
cp.paragraph_format.page_break_before = True
cp.paragraph_format.first_line_indent = Cm(0)
cp.paragraph_format.alignment = WD_ALIGN_PARAGRAPH.CENTER
cp.paragraph_format.space_after = Pt(12)
rr = cp.add_run("СОДЕРЖАНИЕ")
rr.bold = True

anchor = cp
for lvl, text, name in toc:
    if text == "РЕФЕРАТ":
        continue
    el = OxmlElement("w:p")
    anchor._p.addnext(el)
    tp = Paragraph(el, intro._parent)
    f = tp.paragraph_format
    f.first_line_indent = Cm(0)
    f.left_indent = Cm(0.5 * (lvl - 1))
    f.alignment = WD_ALIGN_PARAGRAPH.LEFT
    f.line_spacing_rule = WD_LINE_SPACING.ONE_POINT_FIVE
    f.tab_stops.add_tab_stop(Cm(16.5), WD_TAB_ALIGNMENT.RIGHT, WD_TAB_LEADER.DOTS)
    hl = OxmlElement("w:hyperlink")
    hl.set(qn("w:anchor"), name)
    hl.set(qn("w:history"), "1")
    el.append(hl)

    def run(child=None, text=None):
        r = OxmlElement("w:r")
        if text is not None:
            t = OxmlElement("w:t")
            t.set(qn("xml:space"), "preserve")
            t.text = text
            r.append(t)
        if child is not None:
            r.append(child)
        hl.append(r)

    run(text=text)
    run(child=OxmlElement("w:tab"))
    for kind2, payload in (("begin", None), ("instr", f" PAGEREF {name} \\h "), ("separate", None), ("text", str(PAGES.get(name, "0000"))), ("end", None)):
        if kind2 == "instr":
            it = OxmlElement("w:instrText")
            it.set(qn("xml:space"), "preserve")
            it.text = payload
            run(child=it)
        elif kind2 == "text":
            run(text=payload)
        else:
            fc = OxmlElement("w:fldChar")
            fc.set(qn("w:fldCharType"), kind2)
            run(child=fc)
    anchor = tp

doc.save(OUT)
json.dump([[lvl, text, name] for lvl, text, name in toc], open(OUT + ".toc.json", "w", encoding="utf-8"), ensure_ascii=False)
print("ok", len(toc), "toc entries,", n_tables, "tables,", n_refs, "refs")
