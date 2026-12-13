@file:OptIn(kotlin.js.ExperimentalWasmJsInterop::class)

package ru.mai.points.live

import androidx.compose.foundation.Image
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.ImageBitmap
import androidx.compose.ui.graphics.toComposeImageBitmap
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.semantics.*
import androidx.compose.ui.text.input.*
import androidx.compose.ui.unit.dp
import kotlinx.browser.document
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.launch
import org.jetbrains.skia.Image as SkiaImage
import org.w3c.dom.HTMLInputElement
import org.w3c.dom.events.Event
import org.w3c.files.FileReader
import org.w3c.files.get
import ru.mai.points.*
import ru.mai.points.ui.MerchArt
import kotlin.io.encoding.Base64

internal class Actions(private val scope: CoroutineScope) {
    var busy by mutableStateOf(false)
        private set
    var error by mutableStateOf<String?>(null)
    fun run(block: suspend () -> Unit) {
        if (busy) return
        busy = true
        error = null
        scope.launch {
            try { block() }
            catch (e: CancellationException) { throw e }
            catch (e: Exception) { error = e.message ?: "Не удалось выполнить действие." }
            finally { busy = false }
        }
    }
}

@Composable
internal fun actions(): Actions {
    val scope = rememberCoroutineScope()
    return remember(scope) { Actions(scope) }
}

@Composable
internal fun Notice(text: String) {
    Text(text, color = MaterialTheme.colorScheme.error, modifier = Modifier.semantics { liveRegion = LiveRegionMode.Polite })
}

@Composable
internal fun ActionError(actions: Actions) {
    actions.error?.let { Notice(it) }
}

@Composable
internal fun <T : Any> Remote(key: Any?, load: suspend () -> T, content: @Composable (T, () -> Unit) -> Unit) {
    var attempt by remember(key) { mutableIntStateOf(0) }
    var value by remember(key, attempt) { mutableStateOf<T?>(null) }
    var error by remember(key, attempt) { mutableStateOf<String?>(null) }
    LaunchedEffect(key, attempt) {
        try { value = load() }
        catch (e: CancellationException) { throw e }
        catch (e: Exception) { error = e.message ?: "Не удалось загрузить данные" }
    }
    when {
        error != null -> Panel { Notice(error!!); OutlinedButton(onClick = { attempt++ }) { Text("Повторить") } }
        value != null -> content(value!!) { attempt++ }
        else -> LinearProgressIndicator(Modifier.fillMaxWidth())
    }
}

@Composable
internal fun Field(label: String, text: String, change: (String) -> Unit, kind: KeyboardType = KeyboardType.Text) {
    var reveal by remember { mutableStateOf(false) }
    OutlinedTextField(text, change, modifier = Modifier.fillMaxWidth().semantics { contentDescription = label }, singleLine = true,
        label = { Text(label) }, keyboardOptions = KeyboardOptions(keyboardType = kind),
        visualTransformation = if (kind == KeyboardType.Password && !reveal) PasswordVisualTransformation() else VisualTransformation.None,
        trailingIcon = if (kind == KeyboardType.Password) ({
            TextButton(onClick = { reveal = !reveal }) { Text(if (reveal) "Скрыть" else "Показать") }
        }) else null)
}

@Composable
internal fun Confirm(title: String, text: String, submit: String, busy: Boolean, onDismiss: () -> Unit, onConfirm: () -> Unit) {
    AlertDialog(onDismissRequest = { if (!busy) onDismiss() }, title = { Text(title) }, text = { Text(text) },
        confirmButton = { Button(onClick = onConfirm, enabled = !busy) { Text(if (busy) "Отправляем…" else submit) } },
        dismissButton = { TextButton(onClick = onDismiss, enabled = !busy) { Text("Назад") } })
}

@Composable
internal fun ProductPhoto(api: Api, product: Product) {
    var bitmap by remember(product.photo) { mutableStateOf<ImageBitmap?>(null) }
    LaunchedEffect(product.photo) {
        runCatching { SkiaImage.makeFromEncoded(api.photo(product.photo)).toComposeImageBitmap() }
            .onSuccess { bitmap = it }
    }
    val shape = Modifier.fillMaxWidth().height(132.dp)
    bitmap?.let { Image(it, product.name, shape, contentScale = ContentScale.Fit) } ?: MerchArt("notebook", shape)
}

internal fun pickPhoto(selected: (Upload) -> Unit, fail: (String) -> Unit) {
    val input = document.createElement("input") as HTMLInputElement
    input.type = "file"
    input.accept = "image/png,image/jpeg"
    input.onchange = {
        val file = input.files?.get(0)
        if (file != null) {
            if (file.size.toDouble() > 5 * 1024 * 1024 || file.type !in listOf("image/jpeg", "image/png")) {
                fail("Выберите JPEG или PNG до 5 МБ.")
            } else {
                val reader = FileReader()
                reader.onload = {
                    val bytes = Base64.decode(reader.result.toString().substringAfter(','))
                    selected(Upload(file.name, file.type, bytes))
                }
                reader.onerror = { fail("Не удалось прочитать фотографию.") }
                reader.readAsDataURL(file)
            }
        }
    }
    input.click()
}
