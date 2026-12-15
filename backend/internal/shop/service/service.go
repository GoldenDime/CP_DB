// Package service оформляет заказы и ведёт каталог магазина.
package service

import (
	"context"
	"io"
	"time"

	"github.com/goldendime/it_project/backend/internal/points/model"
	model "github.com/goldendime/it_project/backend/internal/shop/model"
)

// Repository читает витрину и заказы. Запись возможна только через транзакцию.
type Repository interface {
	// Transact выполняет изменения магазина и баллов в общей транзакции от имени указанного
	// пользователя.
	Transact(ctx context.Context, actorID int64, action func(context.Context, Tx) error) error

	// Products возвращает страницу товаров с учётом выбранного режима каталога.
	Products(context.Context, model.Catalog, model.Page) ([]model.Product, error)

	// Order возвращает заказ по ID с учётом последнего события.
	Order(context.Context, int64) (model.Order, error)

	// OrderByCode находит заказ по коду выдачи.
	OrderByCode(context.Context, string) (model.Order, error)

	// Orders возвращает заказы студента от новых к старым с фильтром по статусу.
	Orders(context.Context, int64, string, model.Page) ([]model.Order, error)
}

// Tx удерживает блокировки до фиксации заказа, движения и изменения остатка.
type Tx interface {
	// Points даёт доступ к операциям с баллами в текущей транзакции.
	Points() Points

	// LockProduct блокирует товар и возвращает его текущую цену и остаток.
	LockProduct(context.Context, int32) (model.Product, error)

	// CreateProduct добавляет товар в каталог и возвращает сохранённую карточку.
	CreateProduct(context.Context, model.Product) (model.Product, error)

	// UpdateProduct сохраняет изменения карточки товара и возвращает её новое состояние.
	UpdateProduct(context.Context, model.Product) (model.Product, error)

	// CreateOrder создаёт заказ с кодом выдачи и ценой на момент покупки. Возвращает ID заказа.
	CreateOrder(context.Context, int64, model.Product, time.Time) (int64, error)

	// LockOrder блокирует заказ, затем перечитывает его состояние с учётом событий, записанных за время
	// ожидания.
	LockOrder(context.Context, int64) (model.Order, error)

	// Order возвращает заказ по ID с учётом последнего события.
	Order(context.Context, int64) (model.Order, error)

	// AddEvent добавляет событие с очередной ревизией заказа и ID исполнителя.
	AddEvent(context.Context, OrderEvent) error
}

type OrderEvent struct {
	OrderID int64
	ActorID int64
	Event   model.Event
}

type Points interface {
	// LockKey ставит запросы одного исполнителя с одинаковым ключом в очередь до завершения транзакции.
	LockKey(context.Context, int64, string) error

	// GetOperation ищет операцию по исполнителю и ключу повтора. Возвращает nil, если ключ ещё не
	// использован.
	GetOperation(context.Context, int64, string) (*points.Operation, error)

	// LockBalance блокирует строку баланса и возвращает актуальную сумму после ожидания других операций.
	LockBalance(context.Context, int64) (int64, error)

	// CreateOperation проверяет основание и проводит движение баллов. При точном повторе возвращает ID
	// прежней операции.
	CreateOperation(context.Context, points.CreateOperationParams) (int64, error)
}

type Balances interface {
	// GetBalance возвращает текущий баланс студента для показа без блокировки счёта.
	GetBalance(context.Context, int64) (points.Balance, error)
}

type Photos interface {
	// Save проверяет и загружает изображение в хранилище, возвращая ключ для карточки товара.
	Save(context.Context, []byte) (string, error)

	// Open открывает поток фотографии по ключу и возвращает MIME-тип. Поток закрывает вызывающий код.
	Open(context.Context, string) (io.ReadCloser, string, error)
}

type Service struct {
	repo     Repository
	balances Balances
	photos   Photos
	now      func() time.Time
}

// New подключает хранилища и часы для проверки срока возврата.
func New(repo Repository, balances Balances, photos Photos, now func() time.Time) *Service {
	return &Service{repo: repo, balances: balances, photos: photos, now: now}
}
