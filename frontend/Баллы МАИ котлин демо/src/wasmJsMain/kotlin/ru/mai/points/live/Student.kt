package ru.mai.points.live

import androidx.compose.foundation.layout.*
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Modifier
import androidx.compose.ui.text.style.TextDecoration
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import io.ktor.http.HttpMethod
import ru.mai.points.*

@Composable
internal fun StudentHome(api: Api, profile: Profile, go: (String) -> Unit) {
    Heading("Мои баллы", profile.fullName)
    Remote(profile.id, { api.get<Balance>("/student/balance") }) { balance, _ ->
        Panel {
            Text("Доступно баллов", color = Muted)
            Text(balance.available, fontSize = 42.sp)
            if (balance.debt != "0") Notice("Задолженность: ${balance.debt} баллов. Ближайшие начисления и возвраты погасят долг.")
            Text("Учётный баланс: ${balance.balance}")
            Text("Обновлён ${formatTime(balance.updated)}", color = Muted)
            Text("Последняя сверка: ${balance.checked?.let(::formatTime) ?: "ещё не проводилась"}", color = Muted)
            Button(onClick = { go("store") }) { Text("Перейти в магазин") }
        }
    }
    Remote(profile.id, { api.list<Order>("/student/orders?status=placed&page_size=1") }) { list, _ ->
        list.firstOrNull()?.let { order -> OrderCard(order) { go("order/${order.id}") } }
    }
    SectionTitle("Последние операции", "Вся история") { go("history") }
    Remote(profile.id, { api.list<Movement>("/student/movements?page_size=3") }) { list, _ ->
        Panel { if (list.isEmpty()) Text("Движений пока нет"); list.forEach { MovementRow(it) } }
    }
}

@Composable
private fun MovementRow(m: Movement) {
    Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
        Text(m.description)
        Text((if (m.amount.startsWith('-')) "" else "+") + m.amount,
            textDecoration = if (m.compensation == null) null else TextDecoration.LineThrough,
            color = if (m.amount.startsWith('-')) Ink else Green)
        Text(formatTime(m.created), color = Muted)
        m.compensation?.let { Text("Отменено • ${m.reason ?: "компенсация"}", color = Muted) }
        m.original?.let { Text("Компенсация исходной операции №$it", color = Muted) }
    }
    HorizontalDivider()
}

@Composable
internal fun DateFilter(apply: (String, String) -> Unit) {
    var from by remember { mutableStateOf("") }
    var to by remember { mutableStateOf("") }
    Panel {
        Field("С даты (ГГГГ-ММ-ДД)", from, { from = it })
        Field("По дату (ГГГГ-ММ-ДД)", to, { to = it })
        OutlinedButton(onClick = { apply(from.trim(), to.trim()) }) { Text("Применить период") }
    }
}

@Composable
internal fun StudentHistory(api: Api) {
    Heading("История баллов")
    var kind by remember { mutableStateOf("all") }
    var dates by remember { mutableStateOf("" to "") }
    val filters = mapOf("Все" to "all", "Посещения" to "attendance", "Покупки" to "purchase")
    Choice("Основание", filters.keys.toList(), filters.entries.first { it.value == kind }.key) { kind = filters.getValue(it) }
    DateFilter { a, b -> dates = a to b }
    Pages(kind to dates, { page ->
        api.list<Movement>(query("/student/movements", "page" to "$page", "kind" to kind, "from" to dates.first, "to" to dates.second))
    }, "Операций за этот период нет") { MovementRow(it) }
}

@Composable
internal fun StudentStatistics(api: Api) {
    Heading("Посещаемость")
    var dates by remember { mutableStateOf("" to "") }
    DateFilter { a, b -> dates = a to b }
    Remote(dates, { api.get<Statistics>(query("/student/attendance", "from" to dates.first, "to" to dates.second)) }) { stats, _ ->
        Panel {
            Text("${stats.from} — ${stats.to}")
            Text("Посещено ${stats.present} из ${stats.total}. Доля: ${stats.percent?.let { "$it%" } ?: "—"}")
        }
        if (stats.items.isEmpty()) Text("За выбранный период отметок нет.")
        stats.items.forEach {
            Panel {
                Text(it.subject); Text("${it.date} · ${it.slot}-я пара · ${lessonKind(it.kind)}", color = Muted)
                Text("${statusLabel(it.status)} · ${it.points} баллов")
            }
        }
    }
}

@Composable
internal fun <T> Pages(key: Any?, load: suspend (Int) -> List<T>, empty: String, item: @Composable (T) -> Unit) {
    var page by remember(key) { mutableIntStateOf(1) }
    var previous by remember(key) { mutableStateOf(emptyList<T>()) }
    previous.forEach { item(it) }
    Remote(key to page, { load(page) }) { items, _ ->
        if (previous.isEmpty() && items.isEmpty()) Text(empty)
        items.forEach { item(it) }
        if (items.size == 50) OutlinedButton(onClick = { previous = previous + items; page++ }) { Text("Показать ещё") }
    }
}

@Composable
internal fun Store(api: Api, go: (String) -> Unit) {
    Heading("Магазин МАИ")
    var version by remember { mutableIntStateOf(0) }
    var selected by remember { mutableStateOf<Product?>(null) }
    var attempt by remember { mutableStateOf("") }
    var unresolved by remember { mutableStateOf(false) }
    val act = actions()
    ActionError(act)
    Pages(version, { page -> api.list<Product>("/showcase?page=$page") }, "Товаров на продаже пока нет") { product ->
        Panel {
            ProductPhoto(api, product)
            Text(product.name, fontSize = 20.sp); Text(product.description)
            Text("${product.price} баллов · ${product.stock} шт.")
            if (product.stock == 0) Text("Нет в наличии", color = Muted)
            else if (!product.canAfford) Text("Не хватает ${product.missing} баллов")
            else OutlinedButton(enabled = selected == null, onClick = {
                selected = product; attempt = newKey(); unresolved = false; act.error = null
            }) { Text("Выбрать товар") }
        }
    }
    selected?.let { product ->
        val submit = { act.run {
            try {
                val order = api.post<Order>("/student/orders", json("product_id" to product.id, "expected_price" to product.price, "idempotency_key" to attempt))
                selected = null; go("order/${order.id}")
            } catch (e: ApiFailure) {
                if (e.status == 0 || e.status >= 500) unresolved = true
                else { selected = null; unresolved = false; version++ }
                throw e
            }
        } }
        if (unresolved) AlertDialog(onDismissRequest = {}, title = { Text("Проверяем оформление заказа") },
            text = { Text("Ответ не получен. Проверить эту покупку можно с прежним ключом или в списке заказов.") },
            confirmButton = { Button(enabled = !act.busy, onClick = submit) { Text("Проверить покупку") } },
            dismissButton = { TextButton(enabled = !act.busy, onClick = { go("orders") }) { Text("Мои заказы") } })
        else Remote(product.id, { api.get<Balance>("/student/balance") }) { b, _ ->
            Confirm(product.name, "${product.description}\nДоступно: ${b.available}. После покупки: ${b.available.toLong() - product.price.toLong()} баллов.",
                "Купить за ${product.price} баллов", act.busy, { selected = null }, submit)
        }
    }
}

@Composable
internal fun OrderCard(order: Order, open: () -> Unit) {
    Panel {
        Text(order.product, fontSize = 20.sp); Tag(statusLabel(order.status), order.status == "issued")
        Text("${order.price} баллов · ${formatTime(order.created)}")
        TextButton(onClick = open) { Text("Открыть заказ") }
    }
}

@Composable
internal fun Orders(api: Api, go: (String) -> Unit) {
    Heading("Мои заказы")
    var activeOnly by remember { mutableStateOf(false) }
    FilterChip(activeOnly, { activeOnly = !activeOnly }, label = { Text("Только к получению") })
    Pages(activeOnly, { page ->
        api.list<Order>(query("/student/orders", "page" to "$page", "status" to if (activeOnly) "placed" else ""))
    }, "Заказов пока нет") { order -> OrderCard(order) { go("order/${order.id}") } }
}

@Composable
internal fun OrderDetails(api: Api, id: String, go: (String) -> Unit) {
    Heading("Ваш заказ", back = { go("orders") })
    Remote(id, { api.get<Order>("/student/orders/$id") }) { order, refresh ->
        Panel {
            Text(order.product, fontSize = 22.sp)
            Text(order.code, fontSize = 36.sp)
            if (order.status == "placed") Text("Покажите код сотруднику магазина")
            Tag(statusLabel(order.status)); Text("Цена при покупке: ${order.price} баллов")
            Text("Оформлен ${formatTime(order.created)}")
            order.issued?.let { Text("Выдан ${formatTime(it)}") }
            order.deadline?.let { Text("Возврат через сотрудника магазина до ${formatTime(it)}") }
            var cancel by remember { mutableStateOf(false) }
            val key = remember(id) { newKey() }
            val act = actions()
            if (order.status == "placed") OutlinedButton(onClick = { cancel = true }) { Text("Отменить заказ") }
            if (cancel) Confirm("Отменить заказ?", "${order.price} баллов вернутся на баланс.", "Отменить заказ", act.busy, { cancel = false }) {
                act.run {
                    try {
                        api.request("/student/orders/$id/cancel", HttpMethod.Post, json("idempotency_key" to key))
                    } finally { cancel = false; refresh() }
                }
            }
            ActionError(act)
            TextButton(onClick = refresh) { Text("Обновить статус") }
        }
    }
}

internal fun lessonKind(kind: String): String = when (kind) {
    "lecture" -> "Лекция"; "practice" -> "Практика"; "lab", "laboratory" -> "Лабораторная"; else -> kind
}
