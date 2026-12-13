@file:OptIn(kotlin.js.ExperimentalWasmJsInterop::class)

package ru.mai.points.live

import io.ktor.client.HttpClient
import io.ktor.client.call.body
import io.ktor.client.engine.js.Js
import io.ktor.client.request.*
import io.ktor.client.request.forms.MultiPartFormDataContent
import io.ktor.client.request.forms.formData
import io.ktor.client.statement.*
import io.ktor.http.*
import kotlinx.browser.window
import kotlinx.coroutines.CancellationException
import kotlinx.serialization.json.*

internal data class Upload(val name: String, val type: String, val bytes: ByteArray)

internal class ApiFailure(
    val status: Int,
    val code: String,
    override val message: String,
    val retrySeconds: Int? = null
) : Exception(message)

internal class Api {
    val client = HttpClient(Js)
    var onAccessChanged: (String) -> Unit = {}

    suspend fun request(path: String, verb: HttpMethod = HttpMethod.Get, payload: Any? = null): String {
        val token = sessionToken()
        val response = try {
            client.request("/api/v1$path") {
                method = verb
                if (token != null) bearerAuth(token)
                accept(ContentType.Application.Json)
                when (payload) {
                    is JsonElement -> { contentType(ContentType.Application.Json); setBody(payload.toString()) }
                    is MultiPartFormDataContent -> setBody(payload)
                }
            }
        } catch (e: CancellationException) {
            throw e
        } catch (_: Exception) {
            throw ApiFailure(0, "offline", "Не удалось связаться с сервером. Проверьте соединение и повторите.")
        }
        val text = response.bodyAsText()
        if (!response.status.isSuccess()) {
            val error = runCatching { wire.parseToJsonElement(text).jsonObject["error"]?.jsonObject }.getOrNull()
            val code = error?.get("code")?.jsonPrimitive?.contentOrNull.orEmpty()
            val detail = error?.get("details") as? JsonObject
            val message = when (code) {
                "price_changed" -> "Цена изменилась. Проверьте новую цену и подтвердите покупку ещё раз."
                "attendance_revision_conflict", "attendance_roster_changed" -> "Ведомость изменилась. Сверьте изменения с новой версией."
                "stock_conflict" -> "Остаток изменился. Откройте актуальную карточку и проверьте остаток."
                else -> error?.get("message")?.jsonPrimitive?.contentOrNull
                    ?: "Сервис временно недоступен. Повторите попытку."
            }
            val retry = response.headers[HttpHeaders.RetryAfter]?.toIntOrNull()
            val extra = when {
                retry != null -> " Следующая попытка через $retry с."
                code == "insufficient_points" && detail?.get("missing_points") != null ->
                    " Не хватает ${detail["missing_points"]?.jsonPrimitive?.content} баллов."
                else -> ""
            }
            if (token != null && token == sessionToken() && code != "invalid_credentials") {
                if (response.status.value == 401) onAccessChanged("expired")
                else if (code == "onboarding_required") onAccessChanged("onboarding")
                else if (response.status.value == 403 && !path.startsWith("/auth/") && path != "/me") onAccessChanged("roles")
            }
            throw ApiFailure(response.status.value, code, message + extra, retry)
        }
        return text
    }

    suspend inline fun <reified T> get(path: String): T = wire.decodeFromString(request(path))
    suspend inline fun <reified T> post(path: String, data: JsonObject): T =
        wire.decodeFromString(request(path, HttpMethod.Post, data))
    suspend inline fun <reified T> list(path: String): List<T> = get<Items<T>>(path).items

    suspend fun photo(path: String): ByteArray = client.get(path).body()
}

internal fun multipart(fields: Map<String, String>, file: Upload?): MultiPartFormDataContent =
    MultiPartFormDataContent(formData {
        fields.forEach { (key, value) -> append(key, value) }
        file?.let {
            append("photo", it.bytes, Headers.build {
                append(HttpHeaders.ContentType, it.type)
                append(HttpHeaders.ContentDisposition, "filename=\"product.${if (it.type == "image/png") "png" else "jpg"}\"")
            })
        }
    })

internal fun json(vararg fields: Pair<String, String>): JsonObject = buildJsonObject {
    fields.forEach { (k, v) -> put(k, v) }
}

internal fun query(path: String, vararg fields: Pair<String, String>): String {
    val params = fields.filter { it.second.isNotEmpty() }.formUrlEncode()
    return if (params.isEmpty()) path else "$path?$params"
}

private const val tokenKey = "mai.points.session"
internal fun sessionToken(): String? = window.localStorage.getItem(tokenKey)
internal fun saveToken(value: String?) {
    if (value == null) window.localStorage.removeItem(tokenKey)
    else window.localStorage.setItem(tokenKey, value)
}

@JsFun("() => crypto.randomUUID()")
internal external fun newKey(): String
@JsFun("value => { const d = new Date(value); return isNaN(d) ? value : d.toLocaleString('ru-RU',{timeZone:'Europe/Moscow',dateStyle:'short',timeStyle:'short'}); }")
internal external fun formatTime(value: String): String
@JsFun("value => Math.max(0, Math.ceil((Date.parse(value) - Date.now())/1000))")
internal external fun remainingSeconds(value: String): Int
@JsFun("offset => { const now = new Date(Date.now()+offset*86400000); return new Intl.DateTimeFormat('sv-SE',{timeZone:'Europe/Moscow'}).format(now); }")
internal external fun moscowDate(offset: Int): String
@JsFun("(value,days) => new Date(Date.parse(value+'T12:00:00Z')+days*86400000).toISOString().slice(0,10)")
internal external fun addDays(value: String, days: Int): String

@JsFun("value => { const time = Date.parse(value+'T12:00:00Z'); return /^\\d{4}-\\d{2}-\\d{2}$/.test(value) && Number.isFinite(time) && new Date(time).toISOString().slice(0,10) === value; }")
internal external fun validDate(value: String): Boolean

@JsFun("() => performance.getEntriesByType('navigation')[0]?.type === 'reload'")
internal external fun wasReloaded(): Boolean
