package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	warehousemodel "github.com/leyl1ne/WarehouseService/internal/model/warehouse"
	zonemodel "github.com/leyl1ne/WarehouseService/internal/model/zone"
)

const zoneColumns = `id, warehouse_id, temperature_zone, temperature_min, temperature_max, humidity_min, humidity_max, total_capacity, used_capacity, free_capacity, is_active, created_at, updated_at`

func scanZone(row pgx.Row) (*zonemodel.Zone, error) {
	var z zonemodel.Zone

	if err := row.Scan(
		&z.ID,
		&z.WarehouseID,
		&z.TemperatureZone,
		&z.TemperatureMin,
		&z.TemperatureMax,
		&z.HumidityMin,
		&z.HumidityMax,
		&z.TotalCapacity,
		&z.UsedCapacity,
		&z.FreeCapacity,
		&z.IsActive,
		&z.CreatedAt,
		&z.UpdatedAt,
	); err != nil {
		return nil, err
	}

	return &z, nil
}

func (r *Repository) CreateZone(ctx context.Context, z zonemodel.Zone) (*zonemodel.Zone, error) {
	const op = "repository.postgres.CreateZone"

	const query = `
		INSERT INTO warehouse_zones (id, warehouse_id, temperature_zone, temperature_min, temperature_max, humidity_min, humidity_max, total_capacity, used_capacity, is_active, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)
		RETURNING ` + zoneColumns

	// free_capacity is a GENERATED column — it is never inserted, only read back.
	created, err := scanZone(r.querier(ctx).QueryRow(ctx, query,
		z.ID,
		z.WarehouseID,
		z.TemperatureZone,
		z.TemperatureMin,
		z.TemperatureMax,
		z.HumidityMin,
		z.HumidityMax,
		z.TotalCapacity,
		z.UsedCapacity,
		z.IsActive,
		z.CreatedAt,
		z.UpdatedAt,
	))
	if err != nil {
		switch {
		case isUniqueViolation(err):
			return nil, fmt.Errorf("%s: %w", op, zonemodel.ErrZoneAlreadyExists)
		case isForeignKeyViolation(err):
			return nil, fmt.Errorf("%s: %w", op, warehousemodel.ErrWarehouseNotFound)
		}
		return nil, fmt.Errorf("%s: query row: %w", op, err)
	}

	return created, nil
}

func (r *Repository) GetZoneByID(ctx context.Context, id uuid.UUID) (*zonemodel.Zone, error) {
	const op = "repository.postgres.GetZoneByID"

	const query = `
		SELECT ` + zoneColumns + `
		FROM warehouse_zones
		WHERE id = $1
	`

	z, err := scanZone(r.querier(ctx).QueryRow(ctx, query, id))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, fmt.Errorf("%s: %w", op, zonemodel.ErrZoneNotFound)
		}
		return nil, fmt.Errorf("%s: queryRow: %w", op, err)
	}

	return z, nil
}

// GetZoneByTemperature returns the zone of a warehouse with the given temperature zone.
func (r *Repository) GetZoneByTemperature(ctx context.Context, warehouseID uuid.UUID, temperatureZone zonemodel.TemperatureZone) (*zonemodel.Zone, error) {
	const op = "repository.postgres.GetZoneByTemperature"

	const query = `
		SELECT ` + zoneColumns + `
		FROM warehouse_zones
		WHERE warehouse_id = $1 AND temperature_zone = $2
	`

	z, err := scanZone(r.querier(ctx).QueryRow(ctx, query, warehouseID, temperatureZone))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, fmt.Errorf("%s: %w", op, zonemodel.ErrZoneNotFound)
		}
		return nil, fmt.Errorf("%s: queryRow: %w", op, err)
	}

	return z, nil
}

func (r *Repository) ListZonesByWarehouse(ctx context.Context, warehouseID uuid.UUID) ([]zonemodel.Zone, error) {
	const op = "repository.postgres.ListZonesByWarehouse"

	const query = `
		SELECT ` + zoneColumns + `
		FROM warehouse_zones
		WHERE warehouse_id = $1
		ORDER BY temperature_zone
	`

	rows, err := r.querier(ctx).Query(ctx, query, warehouseID)
	if err != nil {
		return nil, fmt.Errorf("%s: query: %w", op, err)
	}
	defer rows.Close()

	zones := make([]zonemodel.Zone, 0)
	for rows.Next() {
		z, err := scanZone(rows)
		if err != nil {
			return nil, fmt.Errorf("%s: scan: %w", op, err)
		}
		zones = append(zones, *z)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("%s: rows err: %w", op, err)
	}

	return zones, nil
}

// IncreaseZoneUsedCapacity adds quantity to the zone's used capacity.
// The capacity bound is enforced inside the UPDATE, so concurrent intakes cannot overbook a zone.
// Returns ErrInsufficientCapacity if the zone has less free capacity than quantity.
func (r *Repository) IncreaseZoneUsedCapacity(ctx context.Context, zoneID uuid.UUID, quantity float64) error {
	const op = "repository.postgres.IncreaseZoneUsedCapacity"

	const query = `
		UPDATE warehouse_zones
		SET used_capacity = used_capacity + $2,
			updated_at = $3
		WHERE id = $1 AND used_capacity + $2 <= total_capacity
	`

	tag, err := r.querier(ctx).Exec(ctx, query, zoneID, quantity, time.Now())
	if err != nil {
		return fmt.Errorf("%s: exec: %w", op, err)
	}

	if tag.RowsAffected() == 0 {
		// Zero rows either mean the zone is missing or the bound was violated.
		if _, err := r.GetZoneByID(ctx, zoneID); err != nil {
			if errors.Is(err, zonemodel.ErrZoneNotFound) {
				return fmt.Errorf("%s: %w", op, zonemodel.ErrZoneNotFound)
			}
			return fmt.Errorf("%s: get zone by id: %w", op, err)
		}

		return fmt.Errorf("%s: %w", op, zonemodel.ErrInsufficientCapacity)
	}

	return nil
}
