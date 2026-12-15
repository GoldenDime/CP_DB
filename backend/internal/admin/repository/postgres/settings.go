package postgres

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/goldendime/it_project/backend/internal/admin/model"
)

func (t transaction) SetParameter(ctx context.Context, code, value string, actor int64) error {
	const query = `
		UPDATE parameters
		SET
		    value = $2,
		    updated_by = $3,
		    updated_at = clock_timestamp()
		WHERE code = $1
	`
	tag, err := t.Exec(ctx, query, code, value, actor)
	if err == nil && tag.RowsAffected() == 0 {
		return admin.ErrMissing
	}

	return err
}

func (t transaction) LockSlot(ctx context.Context, n int) (bool, error) {
	var v int
	const query = `
		SELECT slot_no
		FROM time_slots
		WHERE slot_no = $1
		FOR UPDATE
	`
	err := t.QueryRow(ctx, query, n).Scan(&v)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}

	return err == nil, err
}

func (t transaction) SlotUsed(ctx context.Context, n int) (bool, error) {
	var b bool
	const query = `
		SELECT
		    EXISTS (
		        SELECT
		        FROM lessons
		        WHERE slot_no = $1)
	`
	err := t.QueryRow(ctx, query, n).Scan(&b)

	return b, err
}

// CreateSlot использует уникальность номера и при двух параллельных попытках создания.
func (t transaction) CreateSlot(ctx context.Context, slot admin.Slot) error {
	const query = `
		INSERT INTO time_slots (slot_no, starts_at, ends_at)
		VALUES ($1, $2::text::time, $3::text::time)
		ON CONFLICT (slot_no) DO NOTHING
	`
	tag, err := t.Exec(ctx, query, slot.Number, slot.Start, slot.End)
	if err == nil && tag.RowsAffected() == 0 {
		return admin.ErrSlotExists
	}

	return err
}

func (t transaction) UpdateSlot(ctx context.Context, slot admin.Slot) error {
	const query = `
		UPDATE time_slots
		SET
		    starts_at = $2::text::time,
		    ends_at = $3::text::time
		WHERE slot_no = $1
	`
	_, err := t.Exec(ctx, query, slot.Number, slot.Start, slot.End)
	return err
}
