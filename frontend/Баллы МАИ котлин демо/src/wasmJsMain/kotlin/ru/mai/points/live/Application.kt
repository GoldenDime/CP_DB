@file:OptIn(kotlin.js.ExperimentalWasmJsInterop::class)

package ru.mai.points.live

import androidx.compose.foundation.*
import androidx.compose.foundation.layout.*
import androidx.compose.material3.*
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.outlined.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import io.ktor.http.HttpMethod
import kotlinx.browser.window
import kotlinx.coroutines.CancellationException
import org.w3c.dom.events.Event
import ru.mai.points.*

private data class Tab(val path: String, val label: String)
private fun tabs(cabinet: Cabinet): List<Tab> = when (cabinet) {
    Cabinet.STUDENT -> listOf(Tab("home","Главная"), Tab("attendance","Посещаемость"), Tab("store","Магазин"), Tab("orders","Мои заказы"))
    Cabinet.TEACHER -> listOf(Tab("schedule","Расписание"))
    Cabinet.SHOP -> listOf(Tab("lookup","Выдача и возврат"), Tab("catalog","Товары"))
}

@Composable
internal fun Application() {
    val api = remember { Api() }
    var token by remember { mutableStateOf(sessionToken()) }
    var profile by remember { mutableStateOf<Profile?>(null) }
    var onboarding by remember { mutableStateOf(false) }
    var generation by remember { mutableIntStateOf(0) }
    var error by remember { mutableStateOf("") }
    var route by remember {
        val requested = window.location.hash.removePrefix("#/")
        mutableStateOf(if (requested == "store" && wasReloaded()) "orders" else requested)
    }
    var dirty by remember { mutableStateOf(false) }
    var destination by remember { mutableStateOf<String?>(null) }
    var scheduleDate by remember(token) { mutableStateOf(moscowDate(0)) }
    val sessionAction = actions()

    fun clearSession() {
        saveToken(null); token = null; profile = null; onboarding = false
        dirty = false; destination = null; route = ""; window.history.replaceState(null,"","#/")
    }
    fun navigate(next: String) {
        if (next == route) return
        if (dirty) { destination = next; return }
        route = next; window.location.hash = "/$next"
    }
    fun logout() { sessionAction.run {
        try { api.request("/auth/logout", HttpMethod.Post); error = "" }
        catch (e: Exception) { error = "Вы вышли на этом устройстве. Серверное завершение сессии не подтверждено." }
        finally { clearSession() }
    } }
    api.onAccessChanged = { why ->
        when (why) {
            "expired" -> { clearSession(); error = "Сессия завершена. Войдите снова." }
            "onboarding" -> { profile = null; onboarding = true }
            else -> { profile = null; generation++ }
        }
    }
    DisposableEffect(Unit) {
        val storage: (Event) -> Unit = {
            val current = sessionToken()
            if (current != token) { profile = null; onboarding = false; dirty = false; token = current; generation++ }
        }
        val history: (Event) -> Unit = {
            val next = window.location.hash.removePrefix("#/")
            if (dirty && next != route) { destination = next; window.history.replaceState(null,"","#/$route") }
            else route = next
        }
        window.addEventListener("storage", storage); window.addEventListener("hashchange", history)
        onDispose { window.removeEventListener("storage", storage); window.removeEventListener("hashchange", history); api.client.close() }
    }
    LaunchedEffect(token, generation, onboarding) {
        profile = null
        if (token != null && !onboarding) {
            try {
                val user = api.get<Profile>("/me")
                profile = user; error = ""
                if (cabinetFor(route) !in user.cabinets) {
                    route = user.cabinets.firstOrNull()?.route.orEmpty()
                }
                window.history.replaceState(null,"","#/$route")
            } catch (e: CancellationException) { throw e }
            catch (e: ApiFailure) { if (token != null && !onboarding) error = e.message }
        }
    }
    MaterialTheme(colorScheme = AppColors) {
        BoxWithConstraints(Modifier.fillMaxSize().background(Paper)) {
            val compact = maxWidth < 900.dp
            val signed = profile
            val available = signed?.cabinets.orEmpty()
            val active = cabinetFor(route)?.takeIf { it in available } ?: available.firstOrNull()
            val loading = token != null && signed == null && !onboarding
            val menu = if (active == null) emptyList() else tabs(active)
            Column(Modifier.fillMaxSize()) {
                Surface(color = MaterialTheme.colorScheme.surface) {
                    Row(Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 6.dp),
                        verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        Text("Баллы МАИ", modifier = Modifier.weight(1f), fontSize = 21.sp, fontWeight = FontWeight.Medium)
                        if (token != null) TextButton(onClick = { logout() }, enabled = !sessionAction.busy) { Text("Выйти") }
                    }
                }
                if (available.size > 1) {
                    Row(Modifier.fillMaxWidth().background(MaterialTheme.colorScheme.surface)
                        .horizontalScroll(rememberScrollState()).padding(horizontal = 16.dp),
                        horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        available.forEach { c ->
                            FilterChip(selected = c == active, onClick = { navigate(c.route) }, label = { Text(c.title) })
                        }
                    }
                }
                HorizontalDivider()
                Row(Modifier.weight(1f)) {
                    if (!compact && menu.isNotEmpty()) Column(Modifier.width(200.dp).fillMaxHeight().background(MaterialTheme.colorScheme.surface).padding(12.dp)) {
                        Text(active!!.title, color = Muted)
                        menu.forEach { tab -> TextButton(onClick = { navigate(tab.path) }) { Text(tab.label) } }
                    }
                    val state = key(route, token) { rememberScrollState() }
                    Column(Modifier.weight(1f).fillMaxHeight().verticalScroll(state).padding(if (compact) 16.dp else 32.dp),
                        verticalArrangement = Arrangement.spacedBy(16.dp)) {
                        if (error.isNotEmpty()) Notice(error)
                        when {
                            token == null || onboarding -> Access(api, onboarding, { next ->
                                saveToken(next.token); token = next.token; onboarding = next.onboarding; profile = null; error = ""; generation++
                            }, { logout() })
                            loading -> if (error.isEmpty()) LinearProgressIndicator(Modifier.fillMaxWidth())
                                else OutlinedButton(onClick = { error = ""; generation++ }) { Text("Повторить") }
                            signed == null -> Unit
                            signed.studentDomain && signed.studentId == null && (active == null || route == "enroll") ->
                                Enroll(api) { generation++ }
                            active == null -> Panel {
                                Text(if ("admin" in signed.roles.orEmpty()) "Клиентский кабинет администратора не предусмотрен в текущей версии."
                                     else "Роль ещё не назначена. Обратитесь к администратору.")
                                OutlinedButton(onClick = { generation++ }) { Text("Проверить доступ") }
                            }
                            cabinetFor(route) !in available -> LaunchedEffect(route, signed) { navigate(active.route) }
                            else -> key(signed.id, route) {
                                if (signed.studentDomain && signed.studentId == null)
                                    TextButton(onClick = { navigate("enroll") }) { Text("Выбрать учебную группу") }
                                when (route.substringBefore('/')) {
                                    "home" -> StudentHome(api, signed, ::navigate)
                                    "history" -> StudentHistory(api)
                                    "attendance" -> StudentStatistics(api)
                                    "store" -> Store(api, ::navigate)
                                    "orders" -> Orders(api, ::navigate)
                                    "order" -> OrderDetails(api, route.substringAfter('/'), ::navigate)
                                    "schedule" -> Schedule(api, signed, scheduleDate, { scheduleDate = it }, { navigate("lesson/$it") })
                                    "lesson" -> AttendanceSheet(api, route.substringAfter('/'), { dirty = it }, { navigate("schedule") })
                                    "lookup" -> ShopLookup(api, signed)
                                    "catalog" -> ShopCatalog(api)
                                    else -> LaunchedEffect(active) { navigate(active.route) }
                                }
                            }
                        }
                    }
                }
                if (compact && menu.isNotEmpty()) Surface {
                    NavigationBar {
                        menu.forEach { tab ->
                            val icon = when (tab.path) {
                                "home" -> Icons.Outlined.Home
                                "attendance", "schedule" -> Icons.Outlined.CalendarMonth
                                "store" -> Icons.Outlined.ShoppingBag
                                "lookup" -> Icons.Outlined.Search
                                else -> Icons.Outlined.Inventory2
                            }
                            NavigationBarItem(selected = tab.path == route.substringBefore('/'), onClick = { navigate(tab.path) },
                                icon = { Icon(icon, null) }, label = { Text(tab.label, fontSize = 11.sp) })
                        }
                    }
                }
            }
            destination?.let { target ->
                Confirm("Покинуть ведомость?", "Неотправленные изменения будут потеряны.", "Выйти без сохранения", false, { destination = null }) {
                    destination = null; dirty = false; navigate(target)
                }
            }
        }
    }
}
