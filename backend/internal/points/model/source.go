package points

// AttendanceSource описывает состояние отметки после её сохранения в ведомости.
// У преподавателя без привязанной учётной записи TeacherID равен нулю.
type AttendanceSource struct {
	StudentID      int64
	TeacherID      int64
	Status         string
	HasActiveAward bool
}

// PurchaseSource хранит цену заказа на момент покупки.
type PurchaseSource struct {
	StudentID int64
	Price     int64
}

// OriginalOperation содержит основание, сумму и факт компенсации оригинала.
type OriginalOperation struct {
	Type         OperationType
	StudentID    int64
	AttendanceID int64
	OrderID      int64
	Amount       int64
	Compensated  bool
}
