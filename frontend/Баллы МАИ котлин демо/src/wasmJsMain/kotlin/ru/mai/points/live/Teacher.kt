package ru.mai.points.live

import androidx.compose.foundation.layout.*
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import io.ktor.http.HttpMethod
import kotlinx.serialization.json.encodeToJsonElement
import ru.mai.points.*

@Composable
internal fun Schedule(api: Api, profile: Profile, date: String, pickDate: (String) -> Unit, open: (String) -> Unit) {
    Heading("Моё расписание", "Время занятий московское")
    if (profile.teacherId == null) { Panel { Text("Расписание ещё не подключено. Обратитесь к администратору.") }; return }
    var input by remember(date) { mutableStateOf(date) }
    Field("Дата (ГГГГ-ММ-ДД)", input, { input = it })
    Row(horizontalArrangement = Arrangement.spacedBy(4.dp)) {
        TextButton(onClick = { pickDate(addDays(date, -1)) }) { Text("Назад") }
        TextButton(onClick = { pickDate(moscowDate(0)) }) { Text("Сегодня") }
        TextButton(onClick = { pickDate(addDays(date, 1)) }) { Text("Вперёд") }
        TextButton(enabled = validDate(input), onClick = { pickDate(input) }) { Text("Найти") }
    }
    Remote(date, { api.list<Lesson>(query("/teacher/lessons", "date" to date)) }) { lessons, _ ->
        if (lessons.isEmpty()) Text("На этот день занятий нет.")
        lessons.forEach { lesson ->
            Panel {
                Text(lesson.subject, fontSize = 21.sp)
                Text("${lesson.slot}-я пара · ${lesson.start.take(5)}–${lesson.end.take(5)} · ${lessonKind(lesson.kind)}")
                Text(listOfNotNull(lesson.room, lesson.groups.joinToString()).joinToString(" · "), color = Muted)
                Tag(when {
                    lesson.submitted == null && lesson.date < moscowDate(0) -> "Не отмечено · срок прошёл"
                    lesson.submitted == null -> "Не отмечено"
                    lesson.canEdit -> "Отмечено"
                    else -> "Зафиксировано"
                })
                OutlinedButton(onClick = { open(lesson.id) }) { Text("Открыть ведомость") }
            }
        }
    }
}

@Composable
internal fun AttendanceSheet(api: Api, id: String, setDirty: (Boolean) -> Unit, back: () -> Unit) {
    Heading("Ведомость посещаемости", back = back)
    var version by remember(id) { mutableIntStateOf(0) }
    var notice by remember(id) { mutableStateOf("") }
    var previousDraft by remember(id) { mutableStateOf(emptyMap<String, String>()) }
    DisposableEffect(id) { onDispose { setDirty(false) } }
    Remote(id to version, { api.get<Sheet>("/teacher/lessons/$id/attendance") }) { sheet, _ ->
        key(id, version) {
            val original = remember { sheet.marks.mapNotNull { m -> m.status?.let { m.student to it } }.toMap() }
            var choices by remember { mutableStateOf(original) }
            val changed = choices != original
            LaunchedEffect(changed) { setDirty(changed) }
            var attempt by remember { mutableStateOf<Submission?>(null) }
            var search by remember { mutableStateOf("") }
            val edit = sheet.marks.filterNot { it.readOnly }
            val act = actions()
            fun choose(value: Map<String, String>) { choices = value; attempt = null; notice = "" }
            if (notice.isNotEmpty()) Text(notice)
            Text("Присутствуют: ${edit.count { choices[it.student] == "present" }} · Без статуса: ${edit.count { choices[it.student] == null }}")
            if (!sheet.canEdit) Text("Ведомость доступна для чтения. Отмечать можно с начала пары до конца дня.")
            else if (edit.isNotEmpty()) {
                OutlinedButton(enabled = !act.busy, onClick = { choose(choices + edit.associate { it.student to "present" }) }) {
                    Text("Отметить всех присутствующими")
                }
            }
            if (sheet.marks.isNotEmpty()) Field("Найти студента", search, { search = it }) else Text("В ведомости нет студентов.")
            sheet.marks.filter { it.name.contains(search.trim(), true) }.groupBy { it.groupNumber }.forEach { (group, marks) ->
                SectionTitle(group)
                marks.sortedWith(compareBy<Mark> { it.isNew }.thenBy { it.name }).forEach { m ->
                    Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
                        Text(m.name)
                        if (m.isNew) Text("Новый студент", color = Blue)
                        previousDraft[m.student]?.takeIf { it != choices[m.student] }?.let {
                            Text("В вашей прежней версии: ${statusLabel(it)}", color = Muted)
                        }
                        if (sheet.canEdit && !m.readOnly) Row(horizontalArrangement = Arrangement.spacedBy(5.dp)) {
                            listOf("present", "absent").forEach { status ->
                                FilterChip(choices[m.student] == status, { choose(choices + (m.student to status)) },
                                    enabled = !act.busy, label = { Text(statusLabel(status)) })
                            }
                        } else Text(statusLabel(m.status), color = Muted)
                        HorizontalDivider()
                    }
                }
            }
            if (changed) Text("Есть неотправленные изменения")
            ActionError(act)
            if (sheet.canEdit) Button(enabled = !act.busy && edit.all { it.student in choices }, onClick = { act.run {
                val data = attempt ?: requireNotNull(sheet.submission(choices, ::newKey)).also { attempt = it }
                try {
                    api.request("/teacher/lessons/$id/attendance", HttpMethod.Put, wire.encodeToJsonElement(data))
                    notice = "Отметка отправлена"; previousDraft = emptyMap(); setDirty(false); version++
                } catch (e: ApiFailure) {
                    if (e.status == 409 || e.code in listOf("attendance_locked", "attendance_not_open", "student_not_in_lesson")) {
                        previousDraft = choices; notice = e.message; setDirty(false); version++
                    } else throw e
                }
            } }) { Text(if (act.busy) "Отправляем…" else "Отправить отметку") }
        }
    }
}
