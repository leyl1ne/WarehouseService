package postgres

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	intakemodel "github.com/leyl1ne/WarehouseService/internal/model/intake"
	intakeservice "github.com/leyl1ne/WarehouseService/internal/service/intake"
)

const intakeRequestColumns = `id, seller_company_id, warehouse_id, zone_id, slot_id, status, rejection_reason, rejection_details, rejected_by, received_by, created_at, updated_at, scheduled_at, received_at, completed_at`

const intakeItemColumns = `id, intake_request_id, product_id, certificate_id, expected_quantity, received_quantity, batch_number, production_date, expiration_date, temperature_zone, created_at, updated_at`

func scanIntakeRequest(row pgx.Row) (*intakemodel.Request, error) {
	var req intakemodel.Request

	if err := row.Scan(
		&req.ID,
		&req.SellerCompanyID,
		&req.WarehouseID,
		&req.ZoneID,
		&req.SlotID,
		&req.Status,
		&req.RejectionReason,
		&req.RejectionDetails,
		&req.RejectedBy,
		&req.ReceivedBy,
		&req.CreatedAt,
		&req.UpdatedAt,
		&req.ScheduledAt,
		&req.ReceivedAt,
		&req.CompletedAt,
	); err != nil {
		return nil, err
	}

	return &req, nil
}

func scanIntakeItem(row pgx.Row) (*intakemodel.Item, error) {
	var item intakemodel.Item

	if err := row.Scan(
		&item.ID,
		&item.IntakeRequestID,
		&item.ProductID,
		&item.CertificateID,
		&item.ExpectedQuantity,
		&item.ReceivedQuantity,
		&item.BatchNumber,
		&item.ProductionDate,
		&item.ExpirationDate,
		&item.TemperatureZone,
		&item.CreatedAt,
		&item.UpdatedAt,
	); err != nil {
		return nil, err
	}

	return &item, nil
}

func (r *Repository) CreateIntakeRequest(ctx context.Context, req intakemodel.Request) (*intakemodel.Request, error) {
	const op = "repository.postgres.CreateIntakeRequest"

	const query = `
		INSERT INTO intake_requests (id, seller_company_id, warehouse_id, zone_id, slot_id, status, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		RETURNING ` + intakeRequestColumns

	created, err := scanIntakeRequest(r.querier(ctx).QueryRow(ctx, query,
		req.ID,
		req.SellerCompanyID,
		req.WarehouseID,
		req.ZoneID,
		req.SlotID,
		req.Status,
		req.CreatedAt,
		req.UpdatedAt,
	))
	if err != nil {
		return nil, fmt.Errorf("%s: query row: %w", op, err)
	}

	return created, nil
}

// CreateIntakeItems inserts the request items. IDs and timestamps are pre-set by the model,
// so nothing is returned — the caller passes the same items it built.
func (r *Repository) CreateIntakeItems(ctx context.Context, items []intakemodel.Item) error {
	const op = "repository.postgres.CreateIntakeItems"

	const query = `
		INSERT INTO intake_request_items (id, intake_request_id, product_id, certificate_id, expected_quantity, batch_number, production_date, expiration_date, temperature_zone, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
	`

	for _, item := range items {
		if _, err := r.querier(ctx).Exec(ctx, query,
			item.ID,
			item.IntakeRequestID,
			item.ProductID,
			item.CertificateID,
			item.ExpectedQuantity,
			item.BatchNumber,
			item.ProductionDate,
			item.ExpirationDate,
			item.TemperatureZone,
			item.CreatedAt,
			item.UpdatedAt,
		); err != nil {
			return fmt.Errorf("%s: exec: %w", op, err)
		}
	}

	return nil
}

func (r *Repository) GetIntakeRequestByID(ctx context.Context, id uuid.UUID) (*intakemodel.Request, error) {
	const op = "repository.postgres.GetIntakeRequestByID"

	const query = `
		SELECT ` + intakeRequestColumns + `
		FROM intake_requests
		WHERE id = $1
	`

	req, err := scanIntakeRequest(r.querier(ctx).QueryRow(ctx, query, id))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, fmt.Errorf("%s: %w", op, intakemodel.ErrIntakeRequestNotFound)
		}
		return nil, fmt.Errorf("%s: queryRow: %w", op, err)
	}

	return req, nil
}

func (r *Repository) ListIntakeRequests(ctx context.Context, filter intakeservice.IntakeRequestFilter, page, limit int) (*intakeservice.IntakeRequestListResult, error) {
	const op = "repository.postgres.ListIntakeRequests"

	var whereClauses []string
	var args []any
	argIdx := 1

	if filter.SellerCompanyID != nil {
		whereClauses = append(whereClauses, fmt.Sprintf("seller_company_id = $%d", argIdx))
		args = append(args, *filter.SellerCompanyID)
		argIdx++
	}

	if filter.WarehouseID != nil {
		whereClauses = append(whereClauses, fmt.Sprintf("warehouse_id = $%d", argIdx))
		args = append(args, *filter.WarehouseID)
		argIdx++
	}

	// WarehouseIDs restricts the list to the given warehouses; an empty slice matches nothing.
	if filter.WarehouseIDs != nil {
		whereClauses = append(whereClauses, fmt.Sprintf("warehouse_id = ANY($%d)", argIdx))
		args = append(args, filter.WarehouseIDs)
		argIdx++
	}

	if filter.Status != nil {
		whereClauses = append(whereClauses, fmt.Sprintf("status = $%d", argIdx))
		args = append(args, *filter.Status)
		argIdx++
	}

	whereStr := ""
	if len(whereClauses) > 0 {
		whereStr = "WHERE " + strings.Join(whereClauses, " AND ")
	}

	// Count query
	countQuery := fmt.Sprintf("SELECT COUNT(*) FROM intake_requests %s", whereStr)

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
		SELECT `+intakeRequestColumns+`
		FROM intake_requests
		%s
		ORDER BY created_at DESC, id
		LIMIT $%d OFFSET $%d
	`, whereStr, argIdx, argIdx+1)

	args = append(args, limit, offset)

	rows, err := r.querier(ctx).Query(ctx, dataQuery, args...)
	if err != nil {
		return nil, fmt.Errorf("%s: query: %w", op, err)
	}
	defer rows.Close()

	requests := make([]intakemodel.Request, 0)
	for rows.Next() {
		req, err := scanIntakeRequest(rows)
		if err != nil {
			return nil, fmt.Errorf("%s: scan: %w", op, err)
		}
		requests = append(requests, *req)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("%s: rows next: %w", op, err)
	}

	return &intakeservice.IntakeRequestListResult{
		Requests: requests,
		Total:    total,
	}, nil
}

func (r *Repository) ListIntakeItems(ctx context.Context, requestID uuid.UUID) ([]intakemodel.Item, error) {
	const op = "repository.postgres.ListIntakeItems"

	const query = `
		SELECT ` + intakeItemColumns + `
		FROM intake_request_items
		WHERE intake_request_id = $1
		ORDER BY created_at, id
	`

	rows, err := r.querier(ctx).Query(ctx, query, requestID)
	if err != nil {
		return nil, fmt.Errorf("%s: query: %w", op, err)
	}
	defer rows.Close()

	items := make([]intakemodel.Item, 0)
	for rows.Next() {
		item, err := scanIntakeItem(rows)
		if err != nil {
			return nil, fmt.Errorf("%s: scan: %w", op, err)
		}
		items = append(items, *item)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("%s: rows err: %w", op, err)
	}

	return items, nil
}

// transitionIntakeRequest runs a status-guarded UPDATE (the request id is always $1) and tells
// apart the reasons for "zero rows updated": the request is missing, or it is no longer in the
// expected status (e.g. a concurrent call has already moved it).
func (r *Repository) transitionIntakeRequest(ctx context.Context, op string, id uuid.UUID, query string, args ...any) (*intakemodel.Request, error) {
	updated, err := scanIntakeRequest(r.querier(ctx).QueryRow(ctx, query, append([]any{id}, args...)...))
	if err == nil {
		return updated, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return nil, fmt.Errorf("%s: query row: %w", op, err)
	}

	if _, err := r.GetIntakeRequestByID(ctx, id); err != nil {
		if errors.Is(err, intakemodel.ErrIntakeRequestNotFound) {
			return nil, fmt.Errorf("%s: %w", op, intakemodel.ErrIntakeRequestNotFound)
		}
		return nil, fmt.Errorf("%s: get intake request by id: %w", op, err)
	}

	return nil, fmt.Errorf("%s: %w", op, intakemodel.ErrInvalidStatusTransition)
}

func (r *Repository) ScheduleIntakeRequest(ctx context.Context, id uuid.UUID, params intakeservice.ScheduleIntakeParams) (*intakemodel.Request, error) {
	const op = "repository.postgres.ScheduleIntakeRequest"

	const query = `
		UPDATE intake_requests
		SET warehouse_id = $2,
		    zone_id = $3,
		    slot_id = $4,
		    status = 'scheduled',
		    scheduled_at = $5,
		    updated_at = $5
		WHERE id = $1 AND status = 'created'
		RETURNING ` + intakeRequestColumns

	return r.transitionIntakeRequest(ctx, op, id, query,
		params.WarehouseID,
		params.ZoneID,
		params.SlotID,
		params.ScheduledAt,
	)
}

// UpdateIntakeItemReceipt records the actually received quantity of an item.
// A non-nil certificateID overrides the certificate attached to the item earlier.
func (r *Repository) UpdateIntakeItemReceipt(ctx context.Context, itemID, requestID uuid.UUID, receivedQuantity float64, certificateID *uuid.UUID, at time.Time) error {
	const op = "repository.postgres.UpdateIntakeItemReceipt"

	const query = `
		UPDATE intake_request_items
		SET received_quantity = $3,
		    certificate_id = COALESCE($4, certificate_id),
		    updated_at = $5
		WHERE id = $1 AND intake_request_id = $2
	`

	tag, err := r.querier(ctx).Exec(ctx, query, itemID, requestID, receivedQuantity, certificateID, at)
	if err != nil {
		return fmt.Errorf("%s: exec: %w", op, err)
	}

	if tag.RowsAffected() == 0 {
		return fmt.Errorf("%s: %w", op, intakemodel.ErrIntakeItemNotFound)
	}

	return nil
}

func (r *Repository) CompleteIntakeRequest(ctx context.Context, id, receivedBy uuid.UUID, at time.Time) (*intakemodel.Request, error) {
	const op = "repository.postgres.CompleteIntakeRequest"

	const query = `
		UPDATE intake_requests
		SET status = 'completed',
		    received_by = $2,
		    received_at = $3,
		    completed_at = $3,
		    updated_at = $3
		WHERE id = $1 AND status IN ('scheduled', 'received')
		RETURNING ` + intakeRequestColumns

	return r.transitionIntakeRequest(ctx, op, id, query, receivedBy, at)
}

func (r *Repository) RejectIntakeRequest(ctx context.Context, id uuid.UUID, params intakeservice.RejectIntakeParams) (*intakemodel.Request, error) {
	const op = "repository.postgres.RejectIntakeRequest"

	const query = `
		UPDATE intake_requests
		SET status = 'rejected',
		    rejection_reason = $2,
		    rejection_details = $3,
		    rejected_by = $4,
		    received_at = $5,
		    updated_at = $5
		WHERE id = $1 AND status IN ('scheduled', 'received')
		RETURNING ` + intakeRequestColumns

	return r.transitionIntakeRequest(ctx, op, id, query,
		params.Reason,
		params.Details,
		params.RejectedBy,
		params.At,
	)
}
