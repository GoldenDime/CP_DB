package ru.mai.points.live

import androidx.compose.foundation.layout.*
import androidx.compose.foundation.selection.toggleable
import androidx.compose.ui.semantics.Role
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.unit.dp
import kotlinx.coroutines.delay
import kotlinx.serialization.json.*
import io.ktor.http.HttpMethod
import ru.mai.points.*

private enum class Mode { LOGIN, REGISTER, RESET, ONBOARD }

@Composable
internal fun Access(api: Api, onboarding: Boolean, authenticated: (Token) -> Unit, logout: () -> Unit) {
    var mode by remember(onboarding) { mutableStateOf(if (onboarding) Mode.ONBOARD else Mode.LOGIN) }
    var email by remember { mutableStateOf("") }
    key(mode) {
        var password by remember { mutableStateOf("") }
        var name by remember { mutableStateOf("") }
        var code by remember { mutableStateOf("") }
        var consent by remember { mutableStateOf<Consent?>(null) }
        var accepted by remember { mutableStateOf(false) }
        var retryAt by remember { mutableStateOf<String?>(null) }
        var wait by remember { mutableIntStateOf(0) }
        var sent by remember { mutableStateOf(false) }
        var result by remember { mutableStateOf("") }
        var consentAttempt by remember { mutableIntStateOf(0) }
        val act = actions()
        val withConsent = mode == Mode.REGISTER || mode == Mode.ONBOARD

        LaunchedEffect(mode, consentAttempt) {
            if (withConsent) {
                try { consent = api.get(if (onboarding) "/auth/onboarding" else "/consent") }
                catch (e: ApiFailure) { act.error = e.message }
            }
        }
        LaunchedEffect(retryAt) {
            val value = retryAt ?: return@LaunchedEffect
            do { wait = remainingSeconds(value); if (wait > 0) delay(1000) } while (wait > 0)
        }

        Heading(when (mode) {
            Mode.LOGIN -> "Вход в Баллы МАИ"
            Mode.REGISTER -> "Регистрация"
            Mode.RESET -> "Восстановление пароля"
            Mode.ONBOARD -> "Первый вход преподавателя"
        })
        Panel(Modifier.widthIn(max = 460.dp)) {
            if (!onboarding) Field("Почта", email, {
                if (email != it) { sent = false; code = ""; retryAt = null; wait = 0; result = "" }
                email = it
            }, KeyboardType.Email)
            if (withConsent) {
                consent?.let { document ->
                    Text(document.text)
                    Row(Modifier.toggleable(accepted, role = Role.Checkbox, onValueChange = { accepted = it }),
                        verticalAlignment = Alignment.CenterVertically) {
                        Checkbox(accepted, null)
                        Text("Согласен на обработку персональных данных")
                    }
                } ?: TextButton(onClick = { consentAttempt++ }) { Text("Загрузить текст согласия") }
            }
            if (mode == Mode.RESET) Text("Если вы преподаватель и ещё не завершили первый вход, получите новый временный пароль у администратора.")
            if (mode == Mode.REGISTER || mode == Mode.RESET) {
                OutlinedButton(enabled = email.contains('@') && (!withConsent || accepted) && !act.busy && wait == 0,
                    onClick = { act.run {
                        val path = if (mode == Mode.REGISTER) "/auth/register/code" else "/auth/password-reset/code"
                        val data = buildJsonObject { put("email", email.trim()); if (withConsent) put("consent", true) }
                        val reply = api.post<CodeSent>(path, data)
                        retryAt = reply.nextRetryAt
                        sent = true
                        result = if (mode == Mode.REGISTER) "Введите код из письма." else "Если сброс доступен, на почту придёт код."
                    } }) { Text(if (wait > 0) "Повтор через $wait с" else if (sent) "Отправить код ещё раз" else "Получить код") }
                if (result.isNotEmpty()) Text(result)
                if (sent) Field("Шестизначный код", code, { code = it.filter(Char::isDigit).take(6) }, KeyboardType.Number)
            }
            if (mode == Mode.LOGIN || onboarding || sent) {
                if (mode == Mode.REGISTER) Field("ФИО", name, { name = it.take(150) })
                Field(if (mode == Mode.RESET || onboarding) "Новый пароль" else "Пароль", password, { password = it }, KeyboardType.Password)
                val valid = when (mode) {
                    Mode.LOGIN -> email.isNotBlank() && password.isNotEmpty()
                    Mode.REGISTER -> code.length == 6 && password.length >= 8 && name.trim().length >= 2 && accepted
                    Mode.RESET -> code.length == 6 && password.length >= 8
                    Mode.ONBOARD -> password.length >= 8 && accepted
                }
                Button(enabled = valid && !act.busy, onClick = { act.run {
                    try {
                        when (mode) {
                            Mode.LOGIN -> authenticated(api.post("/auth/login", json("email" to email.trim(), "password" to password)))
                            Mode.REGISTER, Mode.ONBOARD -> {
                                val data = buildJsonObject {
                                    put("consent", true); put("consent_version", requireNotNull(consent).version)
                                    if (onboarding) put("new_password", password)
                                    else { put("email", email.trim()); put("code", code); put("password", password); put("full_name", name.trim()) }
                                }
                                authenticated(api.post(if (onboarding) "/auth/onboarding" else "/auth/register", data))
                            }
                            Mode.RESET -> {
                                api.request("/auth/password-reset", HttpMethod.Post, json("email" to email.trim(), "code" to code, "new_password" to password))
                                mode = Mode.LOGIN
                            }
                        }
                    } catch (e: ApiFailure) {
                        if (e.code == "consent_version_changed") { accepted = false; consent = null; consentAttempt++ }
                        throw e
                    }
                } }) { Text(if (act.busy) "Отправляем…" else when (mode) {
                    Mode.LOGIN -> "Войти"; Mode.REGISTER -> "Создать аккаунт"; Mode.ONBOARD -> "Завершить первый вход"; Mode.RESET -> "Сменить пароль"
                }) }
            }
            ActionError(act)
            if (mode == Mode.LOGIN) {
                TextButton(onClick = { mode = Mode.REGISTER }) { Text("Создать аккаунт") }
                TextButton(onClick = { mode = Mode.RESET }) { Text("Забыли пароль?") }
            } else if (onboarding) TextButton(onClick = logout) { Text("Выйти") }
            else TextButton(onClick = { mode = Mode.LOGIN }) { Text("Вернуться ко входу") }
        }
    }
}

@Composable
internal fun Enroll(api: Api, done: () -> Unit) {
    Heading("Выберите учебную группу", "После подтверждения группу сможет изменить администратор.")
    Remote(Unit, { api.list<Faculty>("/faculties") }) { faculties, reload ->
        if (faculties.isEmpty()) {
            Panel { Text("Список факультетов пока пуст."); TextButton(onClick = reload) { Text("Обновить") } }
        } else {
            var faculty by remember { mutableStateOf<Faculty?>(null) }
            Choice("Факультет", faculties.map { it.name }, faculty?.name ?: "Выберите факультет") { selected ->
                faculty = faculties.first { it.name == selected }
            }
            faculty?.let { f ->
                Remote(f.id, { api.list<Group>(query("/groups", "faculty_id" to f.id)) }) { groups, refresh ->
                    if (groups.isEmpty()) {
                        Text("У факультета пока нет загруженных групп.")
                        TextButton(onClick = refresh) { Text("Обновить") }
                    } else key(f.id) {
                        var course by remember { mutableStateOf<Int?>(null) }
                        var group by remember(course) { mutableStateOf<Group?>(null) }
                        Choice("Курс", groups.map { it.course }.distinct().sorted().map { it.toString() }, course?.toString() ?: "Выберите курс") {
                            course = it.toInt()
                        }
                        if (course != null) {
                            val options = groups.filter { it.course == course }
                            Choice("Группа", options.map { it.number }, group?.number ?: "Выберите группу") { text -> group = options.first { it.number == text } }
                        }
                        val act = actions()
                        ActionError(act)
                        Button(enabled = group != null && !act.busy, onClick = { act.run {
                            api.request("/me/student", HttpMethod.Post, json("group_id" to requireNotNull(group).id)); done()
                        } }) { Text("Подтвердить группу") }
                    }
                }
            }
        }
    }
}
