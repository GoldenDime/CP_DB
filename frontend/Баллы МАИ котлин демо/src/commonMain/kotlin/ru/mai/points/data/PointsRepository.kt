package ru.mai.points.data

import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue

enum class Role(val label: String) { STUDENT("Студент"), TEACHER("Преподаватель"), SHOP("Магазин") }
enum class OrderStatus(val label: String) { CREATED("Оформлен"), ISSUED("Выдан"), CANCELLED("Отменён"), RETURNED("Возвращён") }
enum class MovementType { ATTENDANCE, PURCHASE, CORRECTION }
data class Student(val id: Int, val name: String, val group: String = "М8О-201БВ-25")
data class Product(val id: Int, val name: String, val description: String, val price: Int, val stock: Int, val onSale: Boolean = true, val kind: String = "notebook")
data class Lesson(val id: Int, val title: String, val date: String, val relativeDay: Int, val slot: Int, val time: String, val kind: String, val room: String, val startHour: Int = 9)
data class Order(val id: Int, val requestId: String, val productId: Int, val name: String, val price: Int, val studentId: Int, val code: String, val status: OrderStatus = OrderStatus.CREATED, val issuedDay: Int? = null)
data class Movement(val id: Int, val studentId: Int, val title: String, val date: String, val value: Int, val type: MovementType, val lessonId: Int? = null, val orderId: Int? = null, val cancelled: String? = null)
data class AppData(val students: List<Student>, val products: List<Product>, val lessons: List<Lesson>, val attendances: Map<String, Boolean>, val movements: List<Movement>, val orders: List<Order>, val day: Int = 0, val hour: Int = 11) {
    fun balance(studentId: Int = 1) = movements.filter { it.studentId == studentId && it.cancelled == null }.sumOf { it.value }
    fun present(lessonId: Int, studentId: Int) = attendances["$lessonId:$studentId"]
}
data class ActionResult(val success: Boolean, val message: String, val orderId: Int? = null)

/** UI depends on this boundary; replace the mock with an API-backed implementation. */
interface PointsRepository {
    val state: AppData
    fun purchase(productId: Int, requestId: String, studentId: Int = 1): ActionResult
    fun cancel(orderId: Int, studentId: Int = 1): ActionResult
    fun issue(orderId: Int, employeeId: Int = 99): ActionResult
    fun returnOrder(orderId: Int, employeeId: Int = 99): ActionResult
    fun saveAttendance(lessonId: Int, values: Map<Int, Boolean>): ActionResult
    fun saveProduct(product: Product): ActionResult
    fun renameStudent(name: String)
    fun reset()
}

class MockPointsRepository : PointsRepository {
    override var state: AppData by mutableStateOf(seedData())
        private set
    private fun fail(message: String) = ActionResult(false, message)
    override fun purchase(productId: Int, requestId: String, studentId: Int): ActionResult {
        state.orders.firstOrNull { it.requestId == requestId }?.let {
            return if (it.studentId == studentId && it.productId == productId) ActionResult(true, "Заказ уже оформлен", it.id) else fail("Эта попытка относится к другой покупке")
        }
        if (state.students.none { it.id == studentId }) return fail("Сначала выберите группу")
        val product = state.products.find { it.id == productId } ?: return fail("Товар не найден")
        if (!product.onSale) return fail("Товар снят с продажи")
        if (product.stock == 0) return fail("Товар закончился")
        val missing = product.price - state.balance(studentId)
        if (missing > 0) return fail("Не хватает $missing ${pointsWord(missing)}")
        val id = (state.orders.maxOfOrNull { it.id } ?: 100) + 1
        val code = "BK" + id.toString().map { "23456789AB"[it.digitToInt()] }.joinToString("").padStart(4, 'C')
        val order = Order(id, requestId, productId, product.name, product.price, studentId, code)
        state = state.copy(
            products = state.products.map { if (it.id == productId) it.copy(stock = it.stock - 1) else it },
            orders = listOf(order) + state.orders,
            movements = listOf(Movement(nextMovementId(), studentId, "Покупка: ${product.name}", "16 ноября · только что", -product.price, MovementType.PURCHASE, orderId = id)) + state.movements
        )
        return ActionResult(true, "Заказ оформлен. Можно забирать!", id)
    }
    override fun cancel(orderId: Int, studentId: Int): ActionResult {
        val order = state.orders.find { it.id == orderId && it.studentId == studentId } ?: return fail("Заказ не найден")
        if (order.status != OrderStatus.CREATED) return fail("Можно отменить только заказ до выдачи")
        restoreOrder(order, OrderStatus.CANCELLED, "Заказ отменён")
        return ActionResult(true, "Заказ отменён. Баллы возвращены")
    }
    override fun issue(orderId: Int, employeeId: Int): ActionResult {
        val order = state.orders.find { it.id == orderId } ?: return fail("Заказ не найден")
        if (order.studentId == employeeId) return fail("Свой заказ должен выдать другой сотрудник")
        if (order.status != OrderStatus.CREATED) return fail("Заказ уже ${order.status.label.lowercase()}")
        state = state.copy(orders = state.orders.map { if (it.id == orderId) it.copy(status = OrderStatus.ISSUED, issuedDay = state.day) else it })
        return ActionResult(true, "Заказ выдан. Спасибо!")
    }
    override fun returnOrder(orderId: Int, employeeId: Int): ActionResult {
        val order = state.orders.find { it.id == orderId } ?: return fail("Заказ не найден")
        if (order.studentId == employeeId) return fail("Возврат своего заказа принимает другой сотрудник")
        if (order.status != OrderStatus.ISSUED) return fail("Возврат доступен только после выдачи")
        if (state.day - (order.issuedDay ?: state.day) > 14) return fail("Срок возврата истёк")
        restoreOrder(order, OrderStatus.RETURNED, "Товар возвращён")
        return ActionResult(true, "Возврат принят. Баллы возвращены студенту")
    }
    private fun restoreOrder(order: Order, status: OrderStatus, reason: String) {
        state = state.copy(orders = state.orders.map { if (it.id == order.id) it.copy(status = status) else it },
            products = state.products.map { if (it.id == order.productId) it.copy(stock = it.stock + 1) else it },
            movements = state.movements.map { if (it.orderId == order.id) it.copy(cancelled = reason) else it })
    }
    override fun saveAttendance(lessonId: Int, values: Map<Int, Boolean>): ActionResult {
        val lesson = state.lessons.find { it.id == lessonId } ?: return fail("Занятие не найдено")
        if (lesson.relativeDay < state.day) return fail("Отметка зафиксирована. Исправить может администратор")
        if (lesson.relativeDay > state.day || state.hour < lesson.startHour) return fail("Пара ещё не началась")
        if (values.keys != state.students.map { it.id }.toSet()) return fail("Нужно отправить весь список группы")
        val attendance = state.attendances.toMutableMap()
        val movements = state.movements.toMutableList()
        var nextId = nextMovementId()
        values.forEach { (studentId, present) ->
            val key = "$lessonId:$studentId"
            val before = attendance[key]
            if (before != present) {
                if (present) {
                    movements.add(0, Movement(nextId++, studentId, lesson.title, "${lesson.date} · ${lesson.slot}-я пара", 1, MovementType.ATTENDANCE, lessonId))
                    for (i in movements.indices) if (movements[i].lessonId == lessonId && movements[i].studentId == studentId && movements[i].type == MovementType.CORRECTION && movements[i].cancelled == null) movements[i] = movements[i].copy(cancelled = "Отметка восстановлена")
                } else if (before == true) {
                    for (i in movements.indices) if (movements[i].lessonId == lessonId && movements[i].studentId == studentId && movements[i].type == MovementType.ATTENDANCE && movements[i].cancelled == null) movements[i] = movements[i].copy(cancelled = "Отметка исправлена")
                    val balance = movements.filter { it.studentId == studentId && it.cancelled == null }.sumOf { it.value }
                    if (balance < 0) movements.add(0, Movement(nextId++, studentId, "Исправление отметки: ${lesson.title}", lesson.date, -balance, MovementType.CORRECTION, lessonId))
                }
            }
            attendance[key] = present
        }
        state = state.copy(attendances = attendance, movements = movements)
        return ActionResult(true, "Отметки сохранены. Баллы обновлены")
    }
    override fun saveProduct(product: Product): ActionResult {
        if (product.name.isBlank() || product.name.length > 100) return fail("Название: от 1 до 100 символов")
        if (product.description.length > 2000) return fail("Описание: не больше 2000 символов")
        if (product.price <= 0 || product.stock < 0) return fail("Цена должна быть положительной, остаток — неотрицательным")
        val exists = state.products.any { it.id == product.id }
        state = state.copy(products = if (exists) state.products.map { if (it.id == product.id) product else it } else state.products + product.copy(id = state.products.maxOf { it.id } + 1))
        return ActionResult(true, "Товар сохранён")
    }
    override fun renameStudent(name: String) { state = state.copy(students = state.students.map { if (it.id == 1) it.copy(name = name) else it }) }
    override fun reset() { state = seedData() }
    private fun nextMovementId() = (state.movements.maxOfOrNull { it.id } ?: 0) + 1
}

fun pointsWord(n: Int): String = when { n % 100 in 11..14 -> "баллов"; n % 10 == 1 -> "балл"; n % 10 in 2..4 -> "балла"; else -> "баллов" }
fun seedData(): AppData {
    val names = listOf("Алексеева Анна", "Белов Максим", "Васильева Дарья", "Волков Кирилл", "Гаврилова Софья", "Громов Михаил", "Данилова Елена", "Денисов Роман", "Егорова Алиса", "Ефимов Андрей", "Жуков Артём", "Зайцева Полина", "Иванов Павел", "Ильина Виктория", "Козлов Матвей", "Кузнецова Мария", "Лебедев Алексей", "Макарова Дарья", "Морозов Илья", "Никитина Ольга", "Орлов Даниил", "Павлова Ксения", "Петров Никита", "Романова Елизавета", "Семёнов Иван", "Смирнова Анастасия", "Соколов Егор", "Тихонова Варвара", "Фролов Тимофей", "Яковлева Алина")
    val products = listOf(
        Product(1, "Кружка МАИ", "Для кофе перед первой парой и чая после последней. Керамика, 350 мл.", 60, 12, kind = "mug"),
        Product(2, "Шопер МАИ", "Лёгкая хлопковая сумка. Для конспектов, книг и небольших планов на день.", 90, 7, kind = "bag"),
        Product(3, "Блокнот МАИ", "Место для хороших идей. Формат А5, 80 страниц в точку.", 35, 18, kind = "notebook"),
        Product(4, "Худи МАИ", "Тёплое худи спокойного синего цвета с символикой института.", 220, 0, kind = "hoodie")
    )
    val subjects = listOf("Математический анализ", "Линейная алгебра", "Иностранный язык", "Физика")
    val past = (0 until 84).map { i -> Lesson(10+i, subjects[i%4], if(i<4) "13 ноября" else "${2+(i/6)%12} октября", -3-(i/6), i%6+1, "09:00–10:30", if(i%2==0) "Лекция" else "Практика", "304") }
    val today = listOf(Lesson(1, "Математический анализ", "16 ноября", 0, 1, "09:00–10:30", "Лекция", "304"), Lesson(2, "Физика", "16 ноября", 0, 3, "12:45–14:15", "Лабораторная", "218", 12), Lesson(3, "Линейная алгебра", "17 ноября", 1, 2, "10:45–12:15", "Практика", "412", 10))
    val absences = listOf(Lesson(94, "Физика", "12 ноября", -4, 3, "12:45–14:15", "Лабораторная", "218"),Lesson(95, "Математический анализ", "11 ноября", -5, 1, "09:00–10:30", "Лекция", "304"))
    val attendance = (past.map { "${it.id}:1" to true } + absences.map { "${it.id}:1" to false }).toMap()
    val movement = past.mapIndexed { i,l -> Movement(i+1, 1, l.title, "${l.date} · ${l.slot}-я пара", 1, MovementType.ATTENDANCE, l.id) } +
        (0 until 60).map { Movement(1000+it,2,"Посещение занятия","Октябрь 2026",1,MovementType.ATTENDANCE,1000+it) } +
        Movement(2000,2,"Покупка: Кружка МАИ","16 ноября",-60,MovementType.PURCHASE,orderId=100) +
        (0 until 90).map { Movement(3000+it,3,"Посещение занятия","Октябрь 2026",1,MovementType.ATTENDANCE,3000+it) } +
        Movement(4000,3,"Покупка: Шопер МАИ","31 октября",-90,MovementType.PURCHASE,orderId=99)
    return AppData(names.mapIndexed { i,n -> Student(i+1,n) }, products, today+past+absences, attendance, movement,
        listOf(Order(100,"demo-order",1,"Кружка МАИ",60,2,"MA7K2B"),Order(99,"expired-order",2,"Шопер МАИ",90,3,"CT8P3D",OrderStatus.ISSUED,-16)))
}
