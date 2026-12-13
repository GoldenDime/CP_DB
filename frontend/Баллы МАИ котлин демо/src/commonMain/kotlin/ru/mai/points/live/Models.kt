package ru.mai.points.live

import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable
import kotlinx.serialization.json.Json

internal val wire = Json { ignoreUnknownKeys = true }

@Serializable
internal data class Items<T>(val items: List<T>)

@Serializable
internal data class Profile(
    val id: String,
    val email: String,
    @SerialName("full_name") val fullName: String,
    val roles: List<String>?,
    @SerialName("student_id") val studentId: String?,
    @SerialName("group_id") val groupId: String?,
    @SerialName("teacher_id") val teacherId: String?,
    @SerialName("student_domain") val studentDomain: Boolean
) {
    val cabinets: List<Cabinet> get() = buildList {
        if (studentId != null) add(Cabinet.STUDENT)
        if ("teacher" in roles.orEmpty()) add(Cabinet.TEACHER)
        if ("shop" in roles.orEmpty()) add(Cabinet.SHOP)
    }
}

internal enum class Cabinet(val title: String, val route: String) {
    STUDENT("Студент", "home"), TEACHER("Преподаватель", "schedule"), SHOP("Магазин", "lookup")
}

@Serializable
internal data class Token(val token: String, @SerialName("onboarding_required") val onboarding: Boolean = false)

@Serializable
internal data class Consent(@SerialName("consent_version") val version: String, @SerialName("consent_text") val text: String)

@Serializable
internal data class CodeSent(@SerialName("next_retry_at") val nextRetryAt: String)

@Serializable
internal data class Faculty(val id: String, val name: String)

@Serializable
internal data class Group(val id: String, val number: String, val course: Int)

@Serializable
internal data class Balance(
    val balance: String, val available: String, val debt: String,
    @SerialName("updated_at") val updated: String, @SerialName("checked_at") val checked: String?
)

@Serializable
internal data class Movement(
    @SerialName("operation_id") val id: String,
    val amount: String, val description: String, val type: String,
    @SerialName("created_at") val created: String,
    @SerialName("compensation_operation_id") val compensation: String?,
    @SerialName("original_operation_id") val original: String?,
    @SerialName("compensation_reason") val reason: String?
)

@Serializable
internal data class StudentMark(
    @SerialName("lesson_date") val date: String, @SerialName("slot_no") val slot: Int,
    @SerialName("subject_name") val subject: String, val kind: String, val status: String, val points: String
)

@Serializable
internal data class Statistics(
    val items: List<StudentMark>, val total: Int, val present: Int, val percent: Double?, val from: String, val to: String
)

@Serializable
internal data class Lesson(
    val id: String, @SerialName("lesson_date") val date: String, @SerialName("slot_no") val slot: Int,
    @SerialName("starts_at") val start: String, @SerialName("ends_at") val end: String,
    @SerialName("subject_name") val subject: String, val kind: String, val room: String?,
    @SerialName("group_numbers") val groups: List<String>, @SerialName("can_edit") val canEdit: Boolean,
    @SerialName("attendance_submitted_at") val submitted: String?
)

@Serializable
internal data class Mark(
    @SerialName("student_id") val student: String, @SerialName("group_id") val group: Int,
    @SerialName("group_number") val groupNumber: String, @SerialName("full_name") val name: String,
    val status: String?, @SerialName("is_new") val isNew: Boolean, @SerialName("read_only") val readOnly: Boolean
)

@Serializable
internal data class Sheet(
    @SerialName("lesson_id") val lesson: String, @SerialName("attendance_version") val version: String,
    @SerialName("can_edit") val canEdit: Boolean, val marks: List<Mark>
)

@Serializable
internal data class MarkInput(
    @SerialName("student_id") val student: String, @SerialName("group_id") val group: Int,
    val status: String, @SerialName("idempotency_key") val key: String
)

@Serializable
internal data class Submission(@SerialName("expected_version") val version: String, val marks: List<MarkInput>)

internal fun Sheet.submission(choices: Map<String, String>, nextKey: () -> String): Submission? {
    val inputs = marks.filterNot { it.readOnly }.map {
        val value = choices[it.student]
        if (value != "present" && value != "absent") return null
        MarkInput(it.student, it.group, value, nextKey())
    }
    return Submission(version, inputs)
}

@Serializable
internal data class Product(
    val id: String, val name: String, val description: String, val price: String, val stock: Int,
    @SerialName("on_sale") val onSale: Boolean, @SerialName("photo_url") val photo: String,
    @SerialName("can_afford") val canAfford: Boolean, @SerialName("missing_points") val missing: String
)

@Serializable
internal data class Order(
    val id: String, @SerialName("product_name") val product: String, @SerialName("pickup_code") val code: String,
    @SerialName("purchase_price") val price: String, @SerialName("student_id") val student: String,
    @SerialName("student_name") val studentName: String, @SerialName("group_number") val group: String,
    @SerialName("created_at") val created: String, @SerialName("return_deadline") val deadline: String?,
    @SerialName("issued_at") val issued: String?, val status: String,
    @SerialName("can_issue") val canIssue: Boolean? = null, @SerialName("can_return") val canReturn: Boolean? = null
)

internal fun statusLabel(value: String?) = when (value) {
    "placed" -> "Оформлен"
    "issued" -> "Выдан"
    "returned" -> "Возвращён"
    "cancelled" -> "Отменён"
    "present" -> "Присутствовал"
    "absent" -> "Отсутствовал"
    else -> "Не отмечено"
}

internal fun cabinetFor(route: String): Cabinet? = when (route.substringBefore('/')) {
    "home", "attendance", "history", "store", "orders", "order" -> Cabinet.STUDENT
    "schedule", "lesson" -> Cabinet.TEACHER
    "lookup", "catalog" -> Cabinet.SHOP
    else -> null
}
