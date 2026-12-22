package postgres

import (
	"context"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	acceptancemodel "github.com/leyl1ne/WarehouseService/internal/model/acceptance"
	zonemodel "github.com/leyl1ne/WarehouseService/internal/model/zone"
	fulfillmentservice "github.com/leyl1ne/WarehouseService/internal/service/fulfillment"
)

const acceptanceColumns = `id, warehouse_id, zone_id, category_id, temperature_zone, created_at`

func scanAcceptance(row pgx.Row) (*acceptancemodel.Acceptance, error) {
	var a acceptancemodel.Acceptance

	if err := row.Scan(
		&a.ID,
		&a.WarehouseID,
		&a.ZoneID,
		&a.CategoryID,
		&a.TemperatureZone,
		&a.CreatedAt,
	); err != nil {
		return nil, err
	}

	return &a, nil
}

func (r *Repository) CreateAcceptance(ctx context.Context, a acceptancemodel.Acceptance) (*acceptancemodel.Acceptance, error) {
	const op = "repository.postgres.CreateAcceptance"

	const query = `
		INSERT INTO warehouse_category_acceptance (id, warehouse_id, zone_id, category_id, temperature_zone, created_at)
		VALUES ($1, $2, $3, $4, $5, $6)
		RETURNING ` + acceptanceColumns

	created, err := scanAcceptance(r.querier(ctx).QueryRow(ctx, query,
		a.ID,
		a.WarehouseID,
		a.ZoneID,
		a.CategoryID,
		a.TemperatureZone,
		a.CreatedAt,
	))
	if err != nil {
		switch {
		case isUniqueViolation(err):
			return nil, fmt.Errorf("%s: %w", op, acceptancemodel.ErrAcceptanceAlreadyExists)
		case isForeignKeyViolation(err):
			return nil, fmt.Errorf("%s: %w", op, zonemodel.ErrZoneNotFound)
		}
		return nil, fmt.Errorf("%s: query row: %w", op, err)
	}

	return created, nil
}

func (r *Repository) ListAcceptancesByWarehouse(ctx context.Context, warehouseID uuid.UUID) ([]acceptancemodel.Acceptance, error) {
	const op = "repository.postgres.ListAcceptancesByWarehouse"

	const query = `
		SELECT ` + acceptanceColumns + `
		FROM warehouse_category_acceptance
		WHERE warehouse_id = $1
		ORDER BY created_at, id
	`

	rows, err := r.querier(ctx).Query(ctx, query, warehouseID)
	if err != nil {
		return nil, fmt.Errorf("%s: query: %w", op, err)
	}
	defer rows.Close()

	acceptances := make([]acceptancemodel.Acceptance, 0)
	for rows.Next() {
		a, err := scanAcceptance(rows)
		if err != nil {
			return nil, fmt.Errorf("%s: scan: %w", op, err)
		}
		acceptances = append(acceptances, *a)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("%s: rows err: %w", op, err)
	}

	return acceptances, nil
}

// ListZoneCandidates returns active zones of active warehouses that match the filter:
// temperature zone, non-zero free capacity and (when CategoryIDs is not empty)
// acceptance of every listed category in that zone.
func (r *Repository) ListZoneCandidates(ctx context.Context, filter fulfillmentservice.ZoneCandidateFilter) ([]fulfillmentservice.ZoneCandidate, error) {
	const op = "repository.postgres.ListZoneCandidates"

	var whereClauses []string
	var args []any
	argIdx := 1

	whereClauses = append(whereClauses, fmt.Sprintf("z.temperature_zone = $%d", argIdx))
	args = append(args, filter.TemperatureZone)
	argIdx++

	// Зоны без свободного места кандидатом быть не могут.
	whereClauses = append(whereClauses, "z.free_capacity > 0")

	if len(filter.CategoryIDs) > 0 {
		// The number of distinct accepted categories must equal the number of requested ones:
		// the zone then accepts every category, not just some of them.
		whereClauses = append(whereClauses, fmt.Sprintf(`
		  (
		      SELECT COUNT(DISTINCT ca.category_id)
		      FROM warehouse_category_acceptance ca
		      WHERE ca.zone_id = z.id AND ca.category_id = ANY($%d::uuid[])
		  ) = $%d`, argIdx, argIdx+1))
		args = append(args, filter.CategoryIDs, len(filter.CategoryIDs))
		argIdx += 2
	}

	query := fmt.Sprintf(`
		SELECT w.id, w.company_id, w.name, w.address, w.city, w.latitude, w.longitude,
		       z.id, z.temperature_zone, z.free_capacity
		FROM warehouses w
		JOIN warehouse_zones z ON z.warehouse_id = w.id AND z.is_active = TRUE
		WHERE w.is_active = TRUE
		  AND %s
		ORDER BY z.free_capacity DESC, w.name, w.id
	`, strings.Join(whereClauses, " AND\n\t\t  "))

	rows, err := r.querier(ctx).Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("%s: query: %w", op, err)
	}
	defer rows.Close()

	candidates := make([]fulfillmentservice.ZoneCandidate, 0)
	for rows.Next() {
		var c fulfillmentservice.ZoneCandidate
		if err := rows.Scan(
			&c.WarehouseID,
			&c.WarehouseCompanyID,
			&c.Name,
			&c.Address,
			&c.City,
			&c.Latitude,
			&c.Longitude,
			&c.ZoneID,
			&c.TemperatureZone,
			&c.FreeCapacity,
		); err != nil {
			return nil, fmt.Errorf("%s: scan: %w", op, err)
		}
		candidates = append(candidates, c)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("%s: rows err: %w", op, err)
	}

	return candidates, nil
}
