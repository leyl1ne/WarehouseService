package postgres

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	warehousemodel "github.com/leyl1ne/WarehouseService/internal/model/warehouse"
	warehouseservice "github.com/leyl1ne/WarehouseService/internal/service/warehouse"
)

const warehouseColumns = `id, company_id, name, address, city, latitude, longitude, is_active, created_at, updated_at`

func scanWarehouse(row pgx.Row) (*warehousemodel.Warehouse, error) {
	var w warehousemodel.Warehouse

	if err := row.Scan(
		&w.ID,
		&w.CompanyID,
		&w.Name,
		&w.Address,
		&w.City,
		&w.Latitude,
		&w.Longitude,
		&w.IsActive,
		&w.CreatedAt,
		&w.UpdatedAt,
	); err != nil {
		return nil, err
	}

	return &w, nil
}

func (r *Repository) CreateWarehouse(ctx context.Context, w warehousemodel.Warehouse) (*warehousemodel.Warehouse, error) {
	const op = "repository.postgres.CreateWarehouse"

	const query = `
		INSERT INTO warehouses (id, company_id, name, address, city, latitude, longitude, is_active, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
		RETURNING ` + warehouseColumns

	created, err := scanWarehouse(r.querier(ctx).QueryRow(ctx, query,
		w.ID,
		w.CompanyID,
		w.Name,
		w.Address,
		w.City,
		w.Latitude,
		w.Longitude,
		w.IsActive,
		w.CreatedAt,
		w.UpdatedAt,
	))
	if err != nil {
		return nil, fmt.Errorf("%s: query row: %w", op, err)
	}

	return created, nil
}

func (r *Repository) GetWarehouseByID(ctx context.Context, id uuid.UUID) (*warehousemodel.Warehouse, error) {
	const op = "repository.postgres.GetWarehouseByID"

	const query = `
		SELECT ` + warehouseColumns + `
		FROM warehouses
		WHERE id = $1
	`

	w, err := scanWarehouse(r.querier(ctx).QueryRow(ctx, query, id))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, fmt.Errorf("%s: %w", op, warehousemodel.ErrWarehouseNotFound)
		}
		return nil, fmt.Errorf("%s: queryRow: %w", op, err)
	}

	return w, nil
}

// ListWarehouseIDsByCompany returns the ids of every warehouse owned by the company.
func (r *Repository) ListWarehouseIDsByCompany(ctx context.Context, companyID uuid.UUID) ([]uuid.UUID, error) {
	const op = "repository.postgres.ListWarehouseIDsByCompany"

	const query = `
		SELECT id FROM warehouses WHERE company_id = $1
	`

	rows, err := r.querier(ctx).Query(ctx, query, companyID)
	if err != nil {
		return nil, fmt.Errorf("%s: query: %w", op, err)
	}
	defer rows.Close()

	ids := make([]uuid.UUID, 0)
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("%s: scan: %w", op, err)
		}
		ids = append(ids, id)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("%s: rows err: %w", op, err)
	}

	return ids, nil
}

func (r *Repository) ListWarehouses(ctx context.Context, filter warehouseservice.WarehouseFilter, page, limit int) (*warehouseservice.WarehouseListResult, error) {
	const op = "repository.postgres.ListWarehouses"

	var whereClauses []string
	var args []any
	argIdx := 1

	if filter.CompanyID != nil {
		whereClauses = append(whereClauses, fmt.Sprintf("company_id = $%d", argIdx))
		args = append(args, *filter.CompanyID)
		argIdx++
	}

	if filter.City != nil {
		whereClauses = append(whereClauses, fmt.Sprintf("city = $%d", argIdx))
		args = append(args, *filter.City)
		argIdx++
	}

	if filter.IsActive != nil {
		whereClauses = append(whereClauses, fmt.Sprintf("is_active = $%d", argIdx))
		args = append(args, *filter.IsActive)
		argIdx++
	}

	whereStr := ""
	if len(whereClauses) > 0 {
		whereStr = "WHERE " + strings.Join(whereClauses, " AND ")
	}

	// Count query
	countQuery := fmt.Sprintf("SELECT COUNT(*) FROM warehouses %s", whereStr)

	var total int
	if err := r.querier(ctx).QueryRow(ctx, countQuery, args...).Scan(&total); err != nil {
		return nil, fmt.Errorf("%s: count query row: %w", op, err)
	}

	if page < 1 {
		page = 1
	}

	if limit < 1 {
		limit = 20
	}

	// Data query with pagination
	offset := (page - 1) * limit
	dataQuery := fmt.Sprintf(`
		SELECT %s
		FROM warehouses
		%s
		ORDER BY created_at DESC
		LIMIT $%d OFFSET $%d
	`, warehouseColumns, whereStr, argIdx, argIdx+1)

	args = append(args, limit, offset)

	rows, err := r.querier(ctx).Query(ctx, dataQuery, args...)
	if err != nil {
		return nil, fmt.Errorf("%s: query: %w", op, err)
	}
	defer rows.Close()

	warehouses := make([]warehousemodel.Warehouse, 0)
	for rows.Next() {
		w, err := scanWarehouse(rows)
		if err != nil {
			return nil, fmt.Errorf("%s: scan: %w", op, err)
		}
		warehouses = append(warehouses, *w)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("%s: rows next: %w", op, err)
	}

	return &warehouseservice.WarehouseListResult{
		Warehouses: warehouses,
		Total:      total,
	}, nil
}

// isForeignKeyViolation reports whether err is a PostgreSQL FK constraint error.
func isForeignKeyViolation(err error) bool {
	var pgErr *pgconn.PgError

	return errors.As(err, &pgErr) && pgErr.Code == "23503"
}

// isUniqueViolation reports whether err is a PostgreSQL unique constraint error.
func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError

	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}
