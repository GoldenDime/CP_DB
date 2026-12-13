package ru.mai.points.live

import androidx.compose.foundation.layout.*
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import io.ktor.http.HttpMethod
import kotlinx.serialization.json.*
import ru.mai.points.*

@Composable
internal fun ShopLookup(api: Api, profile: Profile) {
    var code by remember { mutableStateOf("") }
    var order by remember { mutableStateOf<Order?>(null) }
    var confirmReturn by remember { mutableStateOf(false) }
    var notice by remember { mutableStateOf("") }
    var operationKey by remember { mutableStateOf("") }
    val action = actions()
    Heading("Выдача и возврат")
    Panel {
        Field("Код заказа", code, {
            code = it.trim().uppercase().take(6); order = null; notice = ""; action.error = null
        })
        Button(enabled = code.length == 6 && !action.busy && code.all { it in 'A'..'Z' || it in '0'..'9' }, onClick = {
            action.run { order = null; notice = ""; order = api.get("/shop/orders/by-code/$code"); operationKey = newKey() }
        }) { Text("Найти заказ") }
        ActionError(action)
    }
    order?.let { current ->
        suspend fun transition(returning: Boolean) {
            val suffix = if (returning) "return" else "issue"
            val body = if (returning) json("idempotency_key" to operationKey) else json()
            confirmReturn = false
            try {
                order = api.post("/shop/orders/${current.id}/$suffix", body)
                notice = if (returning) "Возврат принят. Баллы возвращены студенту." else "Заказ выдан."
            } catch (e: ApiFailure) {
                order = null
                order = api.get("/shop/orders/by-code/$code")
                throw e
            }
        }
        Panel {
            Tag(statusLabel(current.status)); Text(current.product, fontSize = 22.sp)
            Text("${current.studentName} · ${current.group}"); Text("Цена при покупке: ${current.price} баллов")
            Text("Оформлен ${formatTime(current.created)}")
            current.deadline?.let { Text("Срок возврата: ${formatTime(it)}") }
            if (notice.isNotEmpty()) Text(notice, color = Green)
            when {
                current.student == profile.studentId -> Text("Ваш заказ должен обслужить другой сотрудник.")
                current.status == "placed" && current.canIssue == true -> {
                    Text("Сверьте ФИО с получателем.")
                    Button(enabled = !action.busy, onClick = { action.run { transition(false) } }) { Text("Выдать заказ") }
                }
                current.status == "issued" -> {
                    if (current.canReturn == true) Button(enabled = !action.busy, onClick = { confirmReturn = true }) { Text("Принять возврат") }
                    else Text("Срок возврата истёк.")
                }
            }
        }
        if (confirmReturn) Confirm("Принять возврат?", "${current.product} · студенту вернётся ${current.price} баллов.", "Принять возврат",
            action.busy, { confirmReturn = false }) { action.run { transition(true) } }
    }
}

@Composable
internal fun ShopCatalog(api: Api) {
    var version by remember { mutableIntStateOf(0) }
    var editing by remember { mutableStateOf(false) }
    var original by remember { mutableStateOf<Product?>(null) }
    var onSale by remember { mutableStateOf(true) }
    var notice by remember { mutableStateOf("") }
    if (editing) {
        ProductEditor(api, original, { editing = false }, {
            editing = false; version++; notice = "Товар сохранён."
        }, { message -> editing = false; version++; notice = message })
    } else {
        Heading("Товары")
        if (notice.isNotEmpty()) Text(notice)
        Button(onClick = { original = null; editing = true }) { Text("Добавить товар") }
        Choice("Показывать", listOf("На продаже", "Снятые"), if (onSale) "На продаже" else "Снятые") { onSale = it == "На продаже" }
        Pages(version to onSale, { page -> api.list<Product>("/shop/products?page=$page") }, "В каталоге пока нет товаров.") { product ->
            if (product.onSale == onSale) Panel {
                Text(product.name, fontSize = 20.sp); Text("${product.price} баллов · ${product.stock} шт.")
                TextButton(onClick = { original = product; editing = true }) { Text("Редактировать") }
            }
        }
    }
}

@Composable
private fun ProductEditor(api: Api, original: Product?, back: () -> Unit, done: () -> Unit, reload: (String) -> Unit) {
    var name by remember { mutableStateOf(original?.name.orEmpty()) }
    var description by remember { mutableStateOf(original?.description.orEmpty()) }
    var price by remember { mutableStateOf(original?.price.orEmpty()) }
    var stock by remember { mutableStateOf(original?.stock?.toString().orEmpty()) }
    var onSale by remember { mutableStateOf(original?.onSale ?: true) }
    var file by remember { mutableStateOf<Upload?>(null) }
    var savedFields by remember { mutableStateOf(false) }
    val act = actions()
    Heading(if (original == null) "Добавить товар" else "Редактировать товар", back = back)
    Panel {
        Field("Название", name, { name = it.take(100); savedFields = false })
        OutlinedTextField(description, { description = it.take(2000); savedFields = false }, label = { Text("Описание") })
        Field("Цена в баллах", price, { price = it.filter(Char::isDigit); savedFields = false }, KeyboardType.Number)
        Field("Остаток", stock, { stock = it.filter(Char::isDigit); savedFields = false }, KeyboardType.Number)
        Text("У оформленных заказов сохранится прежняя цена.", color = Muted)
        Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(12.dp)) {
            Switch(onSale, { onSale = it; savedFields = false }); Text("На продаже")
        }
        original?.let { ProductPhoto(api, it) }
        OutlinedButton(enabled = !act.busy, onClick = { pickPhoto({ file = it; act.error = null }, { act.error = it }) }) { Text("Выбрать фото JPEG или PNG") }
        file?.let { Text(it.name) }
        ActionError(act)
        val valid = name.isNotBlank() && (price.toIntOrNull() ?: 0) > 0 && (stock.toIntOrNull() ?: -1) >= 0
        Button(enabled = valid && !act.busy, onClick = { act.run {
            try {
                if (original == null) {
                    val values = mapOf("name" to name.trim(), "description" to description, "price" to price,
                        "stock" to stock, "on_sale" to onSale.toString())
                    api.request("/shop/products", HttpMethod.Post, multipart(values, file))
                } else {
                    if (!savedFields) {
                        val changes = buildJsonObject {
                            if (name.trim() != original.name) put("name", name.trim())
                            if (description != original.description) put("description", description)
                            if (price != original.price) put("price", price)
                            if (onSale != original.onSale) put("on_sale", onSale)
                            if (stock.toInt() != original.stock) { put("stock", stock.toInt()); put("expected_stock", original.stock) }
                        }
                        if (changes.isNotEmpty()) api.request("/shop/products/${original.id}", HttpMethod.Patch, changes)
                        savedFields = true
                    }
                    if (file != null) api.request("/shop/products/${original.id}/photo", HttpMethod.Put, multipart(emptyMap(), file))
                }
                done()
            } catch (e: ApiFailure) {
                if (e.code == "stock_conflict" || e.status == 0 || e.status >= 500) {
                    reload("Перечитайте актуальную карточку перед повтором. ${e.message}")
                } else throw e
            }
        } }) { Text(if (act.busy) "Сохраняем…" else "Сохранить товар") }
    }
}
