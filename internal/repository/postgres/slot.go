package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	slotmodel "github.com/leyl1ne/WarehouseService/internal/model/slot"
	warehousemodel "github.com/leyl1ne/WarehouseService/internal/model/warehouse"
)

const slotColumns = `id, warehouse_id, zone_id, start_time, end_time, max_capacity, booked_capacity, is_active, created_at`

func scanSlot(row pgx.Row) (*slotmodel.Slot, error) {
	var s slotmodel.Slot

	if err := row.Scan(
		&s.ID,
		&s.WarehouseID,
		&s.ZoneID,
		&s.StartTime,
		&s.EndTime,
		&s.MaxCapacity,
		&s.BookedCapacity,
		&s.IsActive,
		&s.CreatedAt,
	); err != nil {
		return nil, err
	}

	return &s, nil
}

func (r *Repository) CreateSlot(ctx context.Context, s slotmodel.Slot) (*slotmodel.Slot, error) {
	const op = "repository.postgres.CreateSlot"

	const query = `
		INSERT INTO intake_slots (id, warehouse_id, zone_id, start_time, end_time, max_capacity, booked_capacity, is_active, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
		RETURNING ` + slotColumns

	created, err := scanSlot(r.querier(ctx).QueryRow(ctx, query,
		s.ID,
		s.WarehouseID,
		s.ZoneID,
		s.StartTime,
		s.EndTime,
		s.MaxCapacity,
		s.BookedCapacity,
		s.IsActive,
		s.CreatedAt,
	))
	if err != nil {
		switch {
		case isForeignKeyViolation(err):
			return nil, fmt.Errorf("%s: %w", op, warehousemodel.ErrWarehouseNotFound)
		}
		return nil, fmt.Errorf("%s: query row: %w", op, err)
	}

	return created, nil
}

func (r *Repository) GetSlotByID(ctx context.Context, id uuid.UUID) (*slotmodel.Slot, error) {
	const op = "repository.postgres.GetSlotByID"

	const query = `
		SELECT ` + slotColumns + `
		FROM intake_slots
		WHERE id = $1
	`

	s, err := scanSlot(r.querier(ctx).QueryRow(ctx, query, id))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, fmt.Errorf("%s: %w", op, slotmodel.ErrSlotNotFound)
		}
		return nil, fmt.Errorf("%s: queryRow: %w", op, err)
	}

	return s, nil
}

// ListSlots returns active slots of the warehouse starting in [from, to).
func (r *Repository) ListSlots(ctx context.Context, warehouseID uuid.UUID, from, to time.Time) ([]slotmodel.Slot, error) {
	const op = "repository.postgres.ListSlots"

	const query = `
		SELECT ` + slotColumns + `
		FROM intake_slots
		WHERE warehouse_id = $1 AND is_active = TRUE AND start_time >= $2 AND start_time < $3
		ORDER BY start_time, id
	`

	rows, err := r.querier(ctx).Query(ctx, query, warehouseID, from, to)
	if err != nil {
		return nil, fmt.Errorf("%s: query: %w", op, err)
	}
	defer rows.Close()

	slots := make([]slotmodel.Slot, 0)
	for rows.Next() {
		s, err := scanSlot(rows)
		if err != nil {
			return nil, fmt.Errorf("%s: scan: %w", op, err)
		}
		slots = append(slots, *s)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("%s: rows err: %w", op, err)
	}

	return slots, nil
}

// BookSlotCapacity adds quantity to the slot's booked capacity.
// The capacity bound is enforced inside the UPDATE, so concurrent bookings cannot overbook a slot.
// Returns ErrSlotCapacityExceeded if the slot has less free capacity than quantity.
func (r *Repository) BookSlotCapacity(ctx context.Context, slotID uuid.UUID, quantity float64) error {
	const op = "repository.postgres.BookSlotCapacity"

	const query = `
		UPDATE intake_slots
		SET booked_capacity = booked_capacity + $2
		WHERE id = $1 AND booked_capacity + $2 <= max_capacity
	`

	tag, err := r.querier(ctx).Exec(ctx, query, slotID, quantity)
	if err != nil {
		return fmt.Errorf("%s: exec: %w", op, err)
	}

	if tag.RowsAffected() == 0 {
		// Zero rows either mean the slot is missing or the bound was violated.
		if _, err := r.GetSlotByID(ctx, slotID); err != nil {
			if errors.Is(err, slotmodel.ErrSlotNotFound) {
				return fmt.Errorf("%s: %w", op, slotmodel.ErrSlotNotFound)
			}
			return fmt.Errorf("%s: get slot by id: %w", op, err)
		}

		return fmt.Errorf("%s: %w", op, slotmodel.ErrSlotCapacityExceeded)
	}

	return nil
}

// ReleaseSlotCapacity returns a previously booked quantity back to the slot's free capacity
// (the intake request was rejected and the seller will not come).
// A missing slot or a booking that is already released is not an error: nothing left to release.
func (r *Repository) ReleaseSlotCapacity(ctx context.Context, slotID uuid.UUID, quantity float64) error {
	const op = "repository.postgres.ReleaseSlotCapacity"

	const query = `
		UPDATE intake_slots
		SET booked_capacity = booked_capacity - $2
		WHERE id = $1 AND booked_capacity >= $2
	`

	if _, err := r.querier(ctx).Exec(ctx, query, slotID, quantity); err != nil {
		return fmt.Errorf("%s: exec: %w", op, err)
	}

	return nil
}
