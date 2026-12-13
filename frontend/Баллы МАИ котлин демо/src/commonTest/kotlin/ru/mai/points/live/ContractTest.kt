package ru.mai.points.live

import kotlin.test.*
import kotlinx.serialization.json.*

class ContractTest {
    private val first = Mark("9007199254740993", 3, "А-01", "Студент", null, true, false)
    private val old = first.copy(student = "9007199254740997", group = 7, status = "present", isNew = false, readOnly = true)
    private val sheet = Sheet("9007199254740994", "9007199254740995", true, listOf(first, old))

    @Test fun ft13_unsetBlocksSubmissionAndHistoricalRowsAreExcluded() {
        assertNull(sheet.submission(emptyMap()) { error("Key requested before status") })
        val batch = sheet.submission(mapOf(first.student to "absent", old.student to "present")) { "unique-attempt" }
        assertEquals(Submission(sheet.version, listOf(MarkInput(first.student, 3, "absent", "unique-attempt"))), batch)
        val data = wire.encodeToJsonElement(requireNotNull(batch)).jsonObject
        assertTrue(data.getValue("expected_version").jsonPrimitive.isString)
        val row = data.getValue("marks").jsonArray.single().jsonObject
        assertEquals("9007199254740993", row.getValue("student_id").jsonPrimitive.content)
        assertFalse(row.getValue("group_id").jsonPrimitive.isString)
    }

    @Test fun ft13_emptyEditableListIsValidAndHasNoMovements() {
        val batch = sheet.copy(marks = listOf(old)).submission(emptyMap()) { error("Unexpected key") }
        assertEquals(Submission(sheet.version, emptyList()), batch)
    }

    @Test fun ft6_negativeBalanceIsPreservedAlongsideDebt() {
        val b = wire.decodeFromString<Balance>("""{"balance":"-9007199254740993","available":"0","debt":"9007199254740993","updated_at":"2026-12-07T06:00:00Z","checked_at":null}""")
        assertEquals(-9007199254740993L, b.balance.toLong())
        assertEquals("0", b.available)
        assertEquals(9007199254740993L, b.debt.toLong())
    }

    @Test fun ft3_routeRestrictionsReflectServerRolesAndStudentRecord() {
        val profile = Profile("15", "test@example.test", "Пользователь", listOf("teacher","admin"), null, null, null, false)
        assertEquals(listOf(Cabinet.TEACHER), profile.cabinets)
        assertTrue(cabinetFor("lesson/9") in profile.cabinets)
        assertFalse(cabinetFor("order/9") in profile.cabinets)
        assertFalse(cabinetFor("lookup") in profile.cabinets)
        val updated = profile.copy(studentId = "15", roles = listOf("shop", "teacher"))
        assertEquals(listOf(Cabinet.STUDENT, Cabinet.TEACHER, Cabinet.SHOP), updated.cabinets)
    }
}
