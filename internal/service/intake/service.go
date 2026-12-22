package intake

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/leyl1ne/WarehouseService/internal/model/auth"
	intakemodel "github.com/leyl1ne/WarehouseService/internal/model/intake"
	slotmodel "github.com/leyl1ne/WarehouseService/internal/model/slot"
	warehousemodel "github.com/leyl1ne/WarehouseService/internal/model/warehouse"
	zonemodel "github.com/leyl1ne/WarehouseService/internal/model/zone"
	"github.com/leyl1ne/WarehouseService/internal/service"
	fulfillmentservice "github.com/leyl1ne/WarehouseService/internal/service/fulfillment"
)

type Service struct {
	repo         Repository
	finder       Finder
	certificates CertificateVerifier
}

func NewService(repo Repository, finder Finder, certificates CertificateVerifier) *Service {
	return &Service{
		repo:         repo,
		finder:       finder,
		certificates: certificates,
	}
}

// CreateIntakeRequest создаёт FBO-заявку на приёмку партии (SELLER своей компании).
// Склад на этом этапе ещё не выбран — статус created.
func (s *Service) CreateIntakeRequest(ctx context.Context, input CreateIntakeRequestInput) (*IntakeRequestDetailOutput, error) {
	const op = "service.intake.CreateIntakeRequest"

	user, ok := auth.UserFromContext(ctx)
	if !ok {
		return nil, fmt.Errorf("%s: %w", op, service.ErrForbidden)
	}

	if !auth.CanCreateIntakeRequest(user) {
		return nil, fmt.Errorf("%s: %w", op, service.ErrForbidden)
	}

	if len(input.Items) == 0 {
		return nil, fmt.Errorf("%s: %w", op, service.NewValidationError(map[string]string{
			"items": "at least one item is required",
		}))
	}

	if user.CompanyID == uuid.Nil {
		return nil, fmt.Errorf("%s: %w", op, service.NewValidationError(map[string]string{
			"company_id": "field is required",
		}))
	}

	ctxTimeout, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	now := time.Now()
	req := intakemodel.Request{
		ID:              uuid.New(),
		SellerCompanyID: user.CompanyID,
		Status:          intakemodel.StatusCreated,
		CreatedAt:       now,
		UpdatedAt:       now,
	}

	items := make([]intakemodel.Item, 0, len(input.Items))
	for i, in := range input.Items {
		item, err := intakemodel.NewItem(req.ID, in.ProductID, intakemodel.ItemParams{
			CertificateID:    in.CertificateID,
			ExpectedQuantity: in.ExpectedQuantity,
			BatchNumber:      in.BatchNumber,
			ProductionDate:   in.ProductionDate,
			ExpirationDate:   in.ExpirationDate,
			TemperatureZone:  in.TemperatureZone,
		})
		if err != nil {
			return nil, fmt.Errorf("%s: %w", op, itemValidationError(i, err))
		}

		// Позиции читаются с сортировкой created_at, id. Точности time.Now() не хватает, чтобы
		// соседние вставки различались, — микросекундный сдвиг сохраняет порядок позиций заявки.
		item.CreatedAt = now.Add(time.Duration(i) * time.Microsecond)
		item.UpdatedAt = item.CreatedAt

		items = append(items, *item)
	}

	var created *intakemodel.Request

	err := s.repo.WithTransaction(ctxTimeout, func(txCtx context.Context) error {
		var err error

		created, err = s.repo.CreateIntakeRequest(txCtx, req)
		if err != nil {
			return fmt.Errorf("create intake request: %w", err)
		}

		if err := s.repo.CreateIntakeItems(txCtx, items); err != nil {
			return fmt.Errorf("create intake items: %w", err)
		}

		// TODO(phase-2-events): INSERT в outbox event_type=intake.requested.

		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("%s: %w", op, err)
	}

	return toIntakeRequestDetailOutput(created, items), nil
}

// ListIntakeRequests — список заявок. SELLER видит свои заявки (по X-Company-ID),
// WAREHOUSE — заявки на свои склады, ADMIN — все.
func (s *Service) ListIntakeRequests(ctx context.Context, filter IntakeRequestFilter, page, limit int) (*IntakeRequestListOutput, error) {
	const op = "service.intake.ListIntakeRequests"

	user, ok := auth.UserFromContext(ctx)
	if !ok {
		return nil, fmt.Errorf("%s: %w", op, service.ErrForbidden)
	}

	if !auth.CanViewIntakeRequests(user) {
		return nil, fmt.Errorf("%s: %w", op, service.ErrForbidden)
	}

	ctxTimeout, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	switch user.Role {
	case auth.RoleSeller:
		sellerCompanyID := user.CompanyID
		filter.SellerCompanyID = &sellerCompanyID
	case auth.RoleWarehouse:
		// Явный фильтр по складу — только для склада, к которому есть доступ.
		if filter.WarehouseID != nil {
			allowed, err := s.hasWarehouseAccess(ctxTimeout, user, *filter.WarehouseID)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", op, err)
			}

			if !allowed {
				return nil, fmt.Errorf("%s: %w", op, service.ErrForbidden)
			}
		}

		warehouseIDs, err := s.repo.ListWarehouseIDsByCompany(ctxTimeout, user.CompanyID)
		if err != nil {
			return nil, fmt.Errorf("%s: list warehouse ids for user: %w", op, err)
		}

		if len(warehouseIDs) == 0 {
			return &IntakeRequestListOutput{
				Requests: make([]IntakeRequestOutput, 0),
			}, nil
		}

		filter.WarehouseIDs = warehouseIDs
	}

	result, err := s.repo.ListIntakeRequests(ctxTimeout, filter, page, limit)
	if err != nil {
		return nil, fmt.Errorf("%s: list intake requests: %w", op, err)
	}

	return toIntakeRequestListOutput(result), nil
}

// GetIntakeRequestByID возвращает заявку с позициями. SELLER — только свою,
// WAREHOUSE — только заявку на своём складе, ADMIN — любую.
func (s *Service) GetIntakeRequestByID(ctx context.Context, id uuid.UUID) (*IntakeRequestDetailOutput, error) {
	const op = "service.intake.GetIntakeRequestByID"

	user, ok := auth.UserFromContext(ctx)
	if !ok {
		return nil, fmt.Errorf("%s: %w", op, service.ErrForbidden)
	}

	ctxTimeout, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	req, err := s.getRequest(ctxTimeout, id)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", op, err)
	}

	allowed, err := s.canViewRequest(ctxTimeout, user, req)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", op, err)
	}

	if !allowed {
		return nil, fmt.Errorf("%s: %w", op, service.ErrForbidden)
	}

	items, err := s.repo.ListIntakeItems(ctxTimeout, id)
	if err != nil {
		return nil, fmt.Errorf("%s: list intake items: %w", op, err)
	}

	return toIntakeRequestDetailOutput(req, items), nil
}

// FindWarehouses подбирает склады, способные принять ВСЕ позиции заявки (владелец-продавец).
// Подбор делает сервис fulfillment: он подтягивает карточки товаров из ProductService
// и ищет склады, где accepts_category, совпадает зона и хватает свободной вместимости.
func (s *Service) FindWarehouses(ctx context.Context, id uuid.UUID, input FindWarehousesInput) ([]fulfillmentservice.Suggestion, error) {
	const op = "service.intake.FindWarehouses"

	user, ok := auth.UserFromContext(ctx)
	if !ok {
		return nil, fmt.Errorf("%s: %w", op, service.ErrForbidden)
	}

	ctxTimeout, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	req, err := s.getRequest(ctxTimeout, id)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", op, err)
	}

	if !auth.OwnsIntakeRequest(user, req.SellerCompanyID) {
		return nil, fmt.Errorf("%s: %w", op, service.ErrForbidden)
	}

	items, err := s.repo.ListIntakeItems(ctxTimeout, id)
	if err != nil {
		return nil, fmt.Errorf("%s: list intake items: %w", op, err)
	}

	needs := make([]fulfillmentservice.ItemNeed, 0, len(items))
	for _, item := range items {
		zone := item.TemperatureZone
		needs = append(needs, fulfillmentservice.ItemNeed{
			ProductID:       item.ProductID,
			Quantity:        item.ExpectedQuantity,
			TemperatureZone: &zone,
		})
	}

	return s.finder.FindWarehousesForItems(ctxTimeout, needs, input.Location)
}

// ScheduleIntake — продавец выбирает склад и слот. Статус: created → scheduled.
// В слоте бронируется суммарное ожидаемое количество по позициям заявки.
func (s *Service) ScheduleIntake(ctx context.Context, id uuid.UUID, input ScheduleIntakeInput) (*IntakeRequestOutput, error) {
	const op = "service.intake.ScheduleIntake"

	user, ok := auth.UserFromContext(ctx)
	if !ok {
		return nil, fmt.Errorf("%s: %w", op, service.ErrForbidden)
	}

	if input.WarehouseID == uuid.Nil || input.SlotID == uuid.Nil {
		return nil, fmt.Errorf("%s: %w", op, service.ErrBadRequest)
	}

	ctxTimeout, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	req, err := s.getRequest(ctxTimeout, id)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", op, err)
	}

	if !auth.OwnsIntakeRequest(user, req.SellerCompanyID) {
		return nil, fmt.Errorf("%s: %w", op, service.ErrForbidden)
	}

	if !req.Status.CanTransitionTo(intakemodel.StatusScheduled) {
		return nil, fmt.Errorf("%s: %w", op, service.ErrInvalidStatusTransition)
	}

	warehouse, err := s.repo.GetWarehouseByID(ctxTimeout, input.WarehouseID)
	if err != nil {
		if errors.Is(err, warehousemodel.ErrWarehouseNotFound) {
			return nil, fmt.Errorf("%s: %w", op, service.ErrWarehouseNotFound)
		}
		return nil, fmt.Errorf("%s: get warehouse by id: %w", op, err)
	}

	// Неактивный склад для продавца не существует: его нет в списке складов.
	if !warehouse.IsActive {
		return nil, fmt.Errorf("%s: %w", op, service.ErrWarehouseNotFound)
	}

	var zoneID *uuid.UUID
	if input.ZoneID != nil {
		zone, err := s.repo.GetZoneByID(ctxTimeout, *input.ZoneID)
		if err != nil {
			if errors.Is(err, zonemodel.ErrZoneNotFound) {
				return nil, fmt.Errorf("%s: %w", op, service.ErrZoneNotFound)
			}
			return nil, fmt.Errorf("%s: get zone by id: %w", op, err)
		}

		if zone.WarehouseID != warehouse.ID || !zone.IsActive {
			return nil, fmt.Errorf("%s: %w", op, service.ErrZoneNotFound)
		}

		zoneID = &zone.ID
	}

	slot, err := s.repo.GetSlotByID(ctxTimeout, input.SlotID)
	if err != nil {
		if errors.Is(err, slotmodel.ErrSlotNotFound) {
			return nil, fmt.Errorf("%s: %w", op, service.ErrSlotNotFound)
		}
		return nil, fmt.Errorf("%s: get slot by id: %w", op, err)
	}

	// Слот другого склада или неактивный слот для продавца не существует.
	if slot.WarehouseID != warehouse.ID || !slot.IsActive {
		return nil, fmt.Errorf("%s: %w", op, service.ErrSlotNotFound)
	}

	items, err := s.repo.ListIntakeItems(ctxTimeout, id)
	if err != nil {
		return nil, fmt.Errorf("%s: list intake items: %w", op, err)
	}

	total, err := s.checkItemZones(ctxTimeout, warehouse.ID, slot, items)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", op, err)
	}

	now := time.Now()
	var scheduled *intakemodel.Request

	err = s.repo.WithTransaction(ctxTimeout, func(txCtx context.Context) error {
		if err := s.repo.BookSlotCapacity(txCtx, slot.ID, total); err != nil {
			switch {
			case errors.Is(err, slotmodel.ErrSlotCapacityExceeded):
				return service.ErrSlotCapacityExceeded
			case errors.Is(err, slotmodel.ErrSlotNotFound):
				return service.ErrSlotNotFound
			}
			return fmt.Errorf("book slot capacity: %w", err)
		}

		var err error

		scheduled, err = s.repo.ScheduleIntakeRequest(txCtx, id, ScheduleIntakeParams{
			WarehouseID: warehouse.ID,
			ZoneID:      zoneID,
			SlotID:      slot.ID,
			ScheduledAt: now,
		})
		if err != nil {
			return mapTransitionError(err)
		}

		// TODO(phase-2-events): INSERT в outbox event_type=intake.scheduled.

		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("%s: %w", op, err)
	}

	return toIntakeRequestOutput(scheduled), nil
}

// ConfirmIntake — WAREHOUSE-оператор подтверждает фактическое получение партии.
//  1. CertificateService.VerifyCertificate для каждого сертификата в позициях.
//  2. Все валидны — фиксируются фактические количества, увеличивается used_capacity зон,
//     статус → completed.
//  3. Хотя бы один невалиден — статус → rejected с reason=certificate_invalid,
//     клиенту возвращается 422 (scenario 3.1).
func (s *Service) ConfirmIntake(ctx context.Context, id uuid.UUID, input ConfirmIntakeInput) (*IntakeRequestDetailOutput, error) {
	const op = "service.intake.ConfirmIntake"

	user, ok := auth.UserFromContext(ctx)
	if !ok {
		return nil, fmt.Errorf("%s: %w", op, service.ErrForbidden)
	}

	if len(input.Items) == 0 {
		return nil, fmt.Errorf("%s: %w", op, service.NewValidationError(map[string]string{
			"items": "at least one item is required",
		}))
	}

	ctxTimeout, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	req, err := s.getRequest(ctxTimeout, id)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", op, err)
	}

	if err := s.checkWarehouseAccess(ctxTimeout, user, req); err != nil {
		return nil, fmt.Errorf("%s: %w", op, err)
	}

	if !req.Status.CanTransitionTo(intakemodel.StatusCompleted) {
		return nil, fmt.Errorf("%s: %w", op, service.ErrInvalidStatusTransition)
	}

	items, err := s.repo.ListIntakeItems(ctxTimeout, id)
	if err != nil {
		return nil, fmt.Errorf("%s: list intake items: %w", op, err)
	}

	confirmed, err := matchConfirmItems(items, input.Items)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", op, err)
	}

	// Шаг 1: верификация сертификатов — вне транзакции, это внешний вызов.
	invalid, err := s.verifyCertificates(ctxTimeout, confirmed)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", op, err)
	}

	if len(invalid) > 0 {
		details := describeInvalidCertificates(invalid)

		if _, err := s.reject(ctxTimeout, req, intakemodel.RejectionReasonCertificateInvalid, &details, user.ID); err != nil {
			return nil, fmt.Errorf("%s: %w", op, err)
		}

		fields := make(map[string]string, len(invalid))
		for _, inv := range invalid {
			fields[fmt.Sprintf("items[%s].certificate_id", inv.itemID)] = "certificate is invalid: " + inv.reason
		}

		return nil, fmt.Errorf("%s: %w", op, service.NewValidationError(fields))
	}

	// Шаг 2: транзакция подтверждения.
	now := time.Now()
	var completed *intakemodel.Request

	err = s.repo.WithTransaction(ctxTimeout, func(txCtx context.Context) error {
		zoneTotals := make(map[zonemodel.TemperatureZone]float64)

		for _, c := range confirmed {
			if err := s.repo.UpdateIntakeItemReceipt(txCtx, c.itemID, id, c.receivedQuantity, c.confirmCertificateID, now); err != nil {
				if errors.Is(err, intakemodel.ErrIntakeItemNotFound) {
					return service.ErrIntakeItemNotFound
				}
				return fmt.Errorf("update intake item receipt: %w", err)
			}

			zoneTotals[c.zone] += c.receivedQuantity
		}

		for zone, quantity := range zoneTotals {
			z, err := s.repo.GetZoneByTemperature(txCtx, *req.WarehouseID, zone)
			if err != nil {
				return fmt.Errorf("get zone by temperature: %w", err)
			}

			if err := s.repo.IncreaseZoneUsedCapacity(txCtx, z.ID, round2(quantity)); err != nil {
				if errors.Is(err, zonemodel.ErrInsufficientCapacity) {
					return service.ErrInsufficientCapacity
				}
				return fmt.Errorf("increase zone used capacity: %w", err)
			}
		}

		var err error

		completed, err = s.repo.CompleteIntakeRequest(txCtx, id, user.ID, now)
		if err != nil {
			return mapTransitionError(err)
		}

		// TODO(phase-2-events): INSERT в outbox event_type=intake.completed
		// и event_type=zone.capacity.changed.

		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("%s: %w", op, err)
	}

	items, err = s.repo.ListIntakeItems(ctxTimeout, id)
	if err != nil {
		return nil, fmt.Errorf("%s: list intake items: %w", op, err)
	}

	return toIntakeRequestDetailOutput(completed, items), nil
}

// RejectIntake — WAREHOUSE-оператор отклоняет приёмку (например, товар испорчен).
func (s *Service) RejectIntake(ctx context.Context, id uuid.UUID, input RejectIntakeInput) (*IntakeRequestOutput, error) {
	const op = "service.intake.RejectIntake"

	user, ok := auth.UserFromContext(ctx)
	if !ok {
		return nil, fmt.Errorf("%s: %w", op, service.ErrForbidden)
	}

	if !intakemodel.IsValidRejectionReason(input.Reason) {
		return nil, fmt.Errorf("%s: %w", op, service.NewValidationError(map[string]string{
			"reason": "invalid value",
		}))
	}

	ctxTimeout, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	req, err := s.getRequest(ctxTimeout, id)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", op, err)
	}

	if err := s.checkWarehouseAccess(ctxTimeout, user, req); err != nil {
		return nil, fmt.Errorf("%s: %w", op, err)
	}

	if !req.Status.CanTransitionTo(intakemodel.StatusRejected) {
		return nil, fmt.Errorf("%s: %w", op, service.ErrInvalidStatusTransition)
	}

	rejected, err := s.reject(ctxTimeout, req, input.Reason, input.Details, user.ID)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", op, err)
	}

	return toIntakeRequestOutput(rejected), nil
}

// ---------------------------------------------------------------------------
// Внутренние помощники
// ---------------------------------------------------------------------------

// confirmedItem — позиция заявки, подтверждённая оператором.
type confirmedItem struct {
	itemID           uuid.UUID
	receivedQuantity float64

	// confirmCertificateID — сертификат из запроса confirm (nil — не передан);
	// именно он записывается в позицию, не затирая ранее привязанный.
	confirmCertificateID *uuid.UUID

	// certificateID — сертификат для верификации: из confirm, иначе привязанный к позиции.
	certificateID *uuid.UUID

	// zone — температурная зона хранения товара (из заявки).
	zone zonemodel.TemperatureZone
}

// matchConfirmItems сверяет позиции из запроса с позициями заявки: каждая позиция заявки
// должна быть подтверждена ровно один раз, чужих позиций быть не должно.
func matchConfirmItems(items []intakemodel.Item, confirmed []intakemodel.ConfirmItem) ([]confirmedItem, error) {
	byID := make(map[uuid.UUID]intakemodel.Item, len(items))
	for _, item := range items {
		byID[item.ID] = item
	}

	seen := make(map[uuid.UUID]struct{}, len(confirmed))
	result := make([]confirmedItem, 0, len(confirmed))

	for _, c := range confirmed {
		item, ok := byID[c.ItemID]
		if !ok {
			return nil, service.ErrIntakeItemNotFound
		}

		if _, dup := seen[c.ItemID]; dup {
			return nil, service.NewValidationError(map[string]string{
				fmt.Sprintf("items[%s]", c.ItemID): "item is confirmed more than once",
			})
		}
		seen[c.ItemID] = struct{}{}

		certificateID := c.CertificateID
		if certificateID == nil {
			certificateID = item.CertificateID
		}

		result = append(result, confirmedItem{
			itemID:               c.ItemID,
			receivedQuantity:     c.ReceivedQuantity,
			confirmCertificateID: c.CertificateID,
			certificateID:        certificateID,
			zone:                 item.TemperatureZone,
		})
	}

	if len(seen) != len(items) {
		fields := make(map[string]string)
		for _, item := range items {
			if _, ok := seen[item.ID]; !ok {
				fields[fmt.Sprintf("items[%s].received_quantity", item.ID)] = "received quantity is required for every item"
			}
		}

		return nil, service.NewValidationError(fields)
	}

	return result, nil
}

// invalidCertificate — сертификат, не прошедший проверку.
type invalidCertificate struct {
	itemID        uuid.UUID
	certificateID uuid.UUID
	reason        string
}

// verifyCertificates проверяет каждый сертификат позиций в CertificateService
// (один вызов на уникальный сертификат). Позиции без сертификата не проверяются:
// certificate_id в позиции nullable по схеме, а контракт требует проверять
// только переданные certificate_id.
func (s *Service) verifyCertificates(ctx context.Context, confirmed []confirmedItem) ([]invalidCertificate, error) {
	verified := make(map[uuid.UUID]*CertificateVerification)

	var invalid []invalidCertificate

	for _, c := range confirmed {
		if c.certificateID == nil {
			continue
		}

		verification, ok := verified[*c.certificateID]
		if !ok {
			// Ошибка вызова CertificateService — не «невалидный сертификат»:
			// заявку нельзя отклонять из-за недоступности соседнего сервиса.
			v, err := s.certificates.VerifyCertificate(ctx, *c.certificateID)
			if err != nil {
				return nil, fmt.Errorf("verify certificate %s: %w", c.certificateID, err)
			}

			verified[*c.certificateID] = v
			verification = v
		}

		if !verification.Valid {
			invalid = append(invalid, invalidCertificate{
				itemID:        c.itemID,
				certificateID: *c.certificateID,
				reason:        verification.Reason,
			})
		}
	}

	return invalid, nil
}

func describeInvalidCertificates(invalid []invalidCertificate) string {
	parts := make([]string, 0, len(invalid))
	for _, inv := range invalid {
		parts = append(parts, fmt.Sprintf("certificate %s: %s", inv.certificateID, inv.reason))
	}

	return strings.Join(parts, "; ")
}

// checkItemZones проверяет, что склад принимает все позиции заявки: у него есть активная зона
// для температурной зоны каждой позиции, а если слот привязан к конкретной зоне — все позиции
// должны храниться именно в ней. Возвращает суммарное ожидаемое количество.
func (s *Service) checkItemZones(ctx context.Context, warehouseID uuid.UUID, slot *slotmodel.Slot, items []intakemodel.Item) (float64, error) {
	zones, err := s.repo.ListZonesByWarehouse(ctx, warehouseID)
	if err != nil {
		return 0, fmt.Errorf("list zones by warehouse: %w", err)
	}

	active := make(map[zonemodel.TemperatureZone]struct{}, len(zones))
	for _, z := range zones {
		if z.IsActive {
			active[z.TemperatureZone] = struct{}{}
		}
	}

	var slotZone *zonemodel.TemperatureZone
	if slot.ZoneID != nil {
		for _, z := range zones {
			if z.ID == *slot.ZoneID {
				zone := z.TemperatureZone
				slotZone = &zone

				break
			}
		}
	}

	total := 0.0
	for _, item := range items {
		if _, ok := active[item.TemperatureZone]; !ok {
			return 0, service.ErrIntakeNotAcceptedByWarehouse
		}

		if slotZone != nil && *slotZone != item.TemperatureZone {
			return 0, service.ErrIntakeNotAcceptedByWarehouse
		}

		total += item.ExpectedQuantity
	}

	return round2(total), nil
}

// reject переводит заявку в статус rejected и освобождает забронированное место в слоте:
// продавец не приедет, место должно вернуться в слот.
func (s *Service) reject(ctx context.Context, req *intakemodel.Request, reason string, details *string, rejectedBy uuid.UUID) (*intakemodel.Request, error) {
	var rejected *intakemodel.Request

	err := s.repo.WithTransaction(ctx, func(txCtx context.Context) error {
		if err := s.releaseSlot(txCtx, req); err != nil {
			return err
		}

		var err error

		rejected, err = s.repo.RejectIntakeRequest(txCtx, req.ID, RejectIntakeParams{
			Reason:     reason,
			Details:    details,
			RejectedBy: rejectedBy,
			At:         time.Now(),
		})
		if err != nil {
			return mapTransitionError(err)
		}

		// TODO(phase-2-events): INSERT в outbox event_type=intake.rejected.

		return nil
	})
	if err != nil {
		return nil, err
	}

	return rejected, nil
}

// releaseSlot возвращает в слот сумму ожидаемых количеств по позициям заявки.
func (s *Service) releaseSlot(ctx context.Context, req *intakemodel.Request) error {
	if req.SlotID == nil {
		return nil
	}

	items, err := s.repo.ListIntakeItems(ctx, req.ID)
	if err != nil {
		return fmt.Errorf("list intake items: %w", err)
	}

	total := 0.0
	for _, item := range items {
		total += item.ExpectedQuantity
	}

	if err := s.repo.ReleaseSlotCapacity(ctx, *req.SlotID, round2(total)); err != nil {
		return fmt.Errorf("release slot capacity: %w", err)
	}

	return nil
}

// getRequest загружает заявку, переводя ошибку «не найдена» в ошибку сервисного слоя.
func (s *Service) getRequest(ctx context.Context, id uuid.UUID) (*intakemodel.Request, error) {
	req, err := s.repo.GetIntakeRequestByID(ctx, id)
	if err != nil {
		if errors.Is(err, intakemodel.ErrIntakeRequestNotFound) {
			return nil, service.ErrIntakeRequestNotFound
		}
		return nil, fmt.Errorf("get intake request by id: %w", err)
	}

	return req, nil
}

// checkWarehouseAccess проверяет, что пользователь имеет доступ к складу, на который
// назначена заявка. Заявка без склада ещё не может обрабатываться складом.
func (s *Service) checkWarehouseAccess(ctx context.Context, user auth.User, req *intakemodel.Request) error {
	if req.WarehouseID == nil {
		return service.ErrInvalidStatusTransition
	}

	allowed, err := s.hasWarehouseAccess(ctx, user, *req.WarehouseID)
	if err != nil {
		return err
	}

	if !allowed {
		return service.ErrForbidden
	}

	return nil
}

// canViewRequest — может ли пользователь просмотреть заявку.
func (s *Service) canViewRequest(ctx context.Context, user auth.User, req *intakemodel.Request) (bool, error) {
	switch user.Role {
	case auth.RoleAdmin:
		return true, nil
	case auth.RoleSeller:
		return auth.OwnsIntakeRequest(user, req.SellerCompanyID), nil
	case auth.RoleWarehouse:
		// Заявка без склада продавцу на складе не видна.
		if req.WarehouseID == nil {
			return false, nil
		}

		return s.hasWarehouseAccess(ctx, user, *req.WarehouseID)
	}

	return false, nil
}

// hasWarehouseAccess — доступ WAREHOUSE-пользователя к складу: его компания — владелец склада.
// Пользователи и компании создаются в UserService; отдельного справочника сотрудников нет.
func (s *Service) hasWarehouseAccess(ctx context.Context, user auth.User, warehouseID uuid.UUID) (bool, error) {
	w, err := s.repo.GetWarehouseByID(ctx, warehouseID)
	if err != nil {
		if errors.Is(err, warehousemodel.ErrWarehouseNotFound) {
			return false, service.ErrWarehouseNotFound
		}
		return false, fmt.Errorf("get warehouse by id: %w", err)
	}

	if user.Role == auth.RoleAdmin {
		return true, nil
	}

	return auth.CanAccessWarehouse(user, w.CompanyID), nil
}

// mapTransitionError переводит ошибки статусного перехода из репозитория в ошибки сервисного слоя.
func mapTransitionError(err error) error {
	switch {
	case errors.Is(err, intakemodel.ErrIntakeRequestNotFound):
		return service.ErrIntakeRequestNotFound
	case errors.Is(err, intakemodel.ErrInvalidStatusTransition):
		return service.ErrInvalidStatusTransition
	}

	return err
}

// itemValidationError переводит ошибки модели позиции в ValidationError с путём items[i].<поле>.
func itemValidationError(index int, err error) error {
	prefix := fmt.Sprintf("items[%d].", index)

	switch {
	case errors.Is(err, intakemodel.ErrProductIDIsRequired):
		return service.NewValidationError(map[string]string{prefix + "product_id": "field is required"})
	case errors.Is(err, intakemodel.ErrInvalidQuantity):
		return service.NewValidationError(map[string]string{prefix + "expected_quantity": "must be greater than zero"})
	case errors.Is(err, intakemodel.ErrInvalidTemperatureZone):
		return service.NewValidationError(map[string]string{prefix + "temperature_zone": "invalid value"})
	case errors.Is(err, intakemodel.ErrIncorrectDateSequence):
		return service.NewValidationError(map[string]string{prefix + "expiration_date": "must not be before production_date"})
	}

	return err
}

// round2 округляет до сотых — количества и вместимость хранятся в NUMERIC(12,2).
func round2(v float64) float64 {
	return math.Round(v*100) / 100
}
