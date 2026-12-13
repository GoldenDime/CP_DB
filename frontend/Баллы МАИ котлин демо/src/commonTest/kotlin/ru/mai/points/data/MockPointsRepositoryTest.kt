package ru.mai.points.data

import kotlin.test.*

class MockPointsRepositoryTest {
    @Test fun purchaseAndRetryHaveOneEffect() {
        val repo=MockPointsRepository()
        val result=repo.purchase(1,"same-request")
        assertTrue(result.success)
        assertEquals(24,repo.state.balance())
        assertEquals(11,repo.state.products.first().stock)
        assertEquals(result.orderId,repo.purchase(1,"same-request").orderId)
        assertEquals(24,repo.state.balance())
        assertEquals(1,repo.state.orders.count{it.studentId==1})
    }
    @Test fun cancellationRestoresBalanceAndStockExactlyOnce() {
        val repo=MockPointsRepository();val id=repo.purchase(1,"cancel").orderId!!
        assertTrue(repo.cancel(id).success)
        assertFalse(repo.cancel(id).success)
        assertEquals(84,repo.state.balance());assertEquals(12,repo.state.products.first().stock)
        assertNotNull(repo.state.movements.first{it.orderId==id}.cancelled)
    }
    @Test fun issueThenReturnRestoresOriginalPrice() {
        val repo=MockPointsRepository();val id=repo.purchase(1,"return").orderId!!
        assertTrue(repo.issue(id).success);assertFalse(repo.issue(id).success);assertFalse(repo.cancel(id).success)
        repo.saveProduct(repo.state.products.first().copy(price=75,onSale=false))
        assertTrue(repo.returnOrder(id).success);assertFalse(repo.returnOrder(id).success)
        assertEquals(84,repo.state.balance());assertFalse(repo.state.products.first().onSale)
        assertEquals(60,repo.state.orders.first{it.id==id}.price)
    }
    @Test fun ownOrderAndExpiredReturnAreRejected() {
        val repo=MockPointsRepository();val id=repo.purchase(1,"own").orderId!!
        assertFalse(repo.issue(id,employeeId=1).success)
        assertTrue(repo.issue(id).success)
        assertFalse(repo.returnOrder(id,employeeId=1).success)
        val before=repo.state
        assertFalse(repo.returnOrder(99).success)
        assertEquals(before,repo.state)
    }
    @Test fun outOfStockAndInsufficientBalanceDoNotMutateState() {
        val repo=MockPointsRepository();val before=repo.state
        assertFalse(repo.purchase(4,"empty").success)
        assertFalse(repo.purchase(2,"insufficient").success)
        assertEquals(before,repo.state)
    }
    @Test fun lastItemCannotBeBoughtTwice() {
        val repo=MockPointsRepository();repo.saveProduct(repo.state.products.first().copy(stock=1,price=20))
        assertTrue(repo.purchase(1,"last1").success)
        assertFalse(repo.purchase(1,"last2").success)
        assertEquals(0,repo.state.products.first().stock)
    }
    @Test fun requestKeyCannotBeReusedForAnotherProduct() {
        val repo=MockPointsRepository();repo.purchase(1,"same")
        val before=repo.state;assertFalse(repo.purchase(3,"same").success);assertEquals(before,repo.state)
    }
    @Test fun attendanceAndBalanceChangeTogetherWithoutDuplicates() {
        val repo=MockPointsRepository();val all=repo.state.students.associate{it.id to true}
        assertTrue(repo.saveAttendance(1,all).success);assertEquals(85,repo.state.balance())
        val before=repo.state;repo.saveAttendance(1,all);assertEquals(before,repo.state)
        repo.saveAttendance(1,all+(1 to false));assertEquals(84,repo.state.balance());assertEquals(false,repo.state.present(1,1))
    }
    @Test fun correctionOfSpentAttendanceNeverMakesBalanceNegative() {
        val repo=MockPointsRepository();val all=repo.state.students.associate{it.id to true}
        repo.saveAttendance(1,all);repo.saveProduct(repo.state.products.first().copy(price=85));repo.purchase(1,"all-points")
        assertEquals(0,repo.state.balance())
        repo.saveAttendance(1,all+(1 to false));assertEquals(0,repo.state.balance())
        repo.saveAttendance(1,all);assertEquals(0,repo.state.balance())
        assertEquals(1,repo.state.movements.count{it.lessonId==1&&it.studentId==1&&it.cancelled==null})
    }
    @Test fun futureAndPastAttendanceAndPartialListsAreRejected() {
        val repo=MockPointsRepository();val all=repo.state.students.associate{it.id to true};val before=repo.state
        assertFalse(repo.saveAttendance(2,all).success)
        assertFalse(repo.saveAttendance(3,all).success)
        assertFalse(repo.saveAttendance(10,all).success)
        assertFalse(repo.saveAttendance(1,mapOf(1 to true)).success)
        assertEquals(before,repo.state)
    }
    @Test fun hiddenProductIsNotPurchasableAndBadEditIsAtomic() {
        val repo=MockPointsRepository();repo.saveProduct(repo.state.products.first().copy(onSale=false))
        assertFalse(repo.purchase(1,"hidden").success)
        val before=repo.state;assertFalse(repo.saveProduct(repo.state.products.first().copy(price=-2)).success);assertEquals(before,repo.state)
    }
    @Test fun resetRestoresEntireDemo() {
        val repo=MockPointsRepository();val before=repo.state
        repo.purchase(1,"test");repo.renameStudent("Другой Студент");repo.reset();assertEquals(before,repo.state)
    }
    @Test fun seededOrderAlsoRestoresItsOwnersPoints() {
        val repo=MockPointsRepository();assertEquals(0,repo.state.balance(2))
        repo.issue(100);assertTrue(repo.returnOrder(100).success)
        assertEquals(60,repo.state.balance(2))
    }
}
