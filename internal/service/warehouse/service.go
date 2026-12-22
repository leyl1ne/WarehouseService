package warehouse

import (
	"context"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/google/uuid"

	acceptancemodel "github.com/leyl1ne/WarehouseService/internal/model/acceptance"
	"github.com/leyl1ne/WarehouseService/internal/model/auth"
	slotmodel "github.com/leyl1ne/WarehouseService/internal/model/slot"
	warehousemodel "github.com/leyl1ne/WarehouseService/internal/model/warehouse"
	zonemodel "github.com/leyl1ne/WarehouseService/internal/model/zone"
	"github.com/leyl1ne/WarehouseService/internal/service"
)

// maxSlotDays — горизонт, на который можно запросить слоты приёмки (days ≤ 90 по OpenAPI).
const maxSlotDays = 90

type Service struct {
	repo Repository
}

func NewService(repo Repository) *Service {
	return &Service{
		repo: repo,
	}
}

// CreateWarehouse создаёт склад. WAREHOUSE-компания или администратор платформы;
// company_id склада берётся из X-Company-ID.
func (s *Service) CreateWarehouse(ctx context.Context, input CreateWarehouseInput) (*WarehouseOutput, error) {
	const op = "service.warehouse.CreateWarehouse"

	user, ok := auth.UserFromContext(ctx)
	if !ok {
		return nil, fmt.Errorf("%s: %w", op, service.ErrForbidden)
	}

	if !auth.CanCreateWarehouse(user) {
		return nil, fmt.Errorf("%s: %w", op, service.ErrForbidden)
	}

	if user.CompanyID == uuid.Nil {
		return nil, fmt.Errorf("%s: %w", op, service.NewValidationError(map[string]string{
			"company_id": "field is required",
		}))
	}

	ctxTimeout, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	now := time.Now()

	created, err := s.repo.CreateWarehouse(ctxTimeout, warehousemodel.Warehouse{
		ID:        uuid.New(),
		CompanyID: user.CompanyID,
		Name:      input.Name,
		Address:   input.Address,
		City:      input.City,
		Latitude:  input.Latitude,
		Longitude: input.Longitude,
		IsActive:  true,
		CreatedAt: now,
		UpdatedAt: now,
	})
	if err != nil {
		return nil, fmt.Errorf("%s: create warehouse: %w", op, err)
	}

	return toWarehouseOutput(created), nil
}

// GetWarehouseByID возвращает склад. Доступен всем аутентифицированным пользователям.
func (s *Service) GetWarehouseByID(ctx context.Context, id uuid.UUID) (*WarehouseOutput, error) {
	const op = "service.warehouse.GetWarehouseByID"

	ctxTimeout, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	w, err := s.repo.GetWarehouseByID(ctxTimeout, id)
	if err != nil {
		if errors.Is(err, warehousemodel.ErrWarehouseNotFound) {
			return nil, fmt.Errorf("%s: %w", op, service.ErrWarehouseNotFound)
		}
		return nil, fmt.Errorf("%s: get warehouse by id: %w", op, err)
	}

	return toWarehouseOutput(w), nil
}

// ListWarehouses возвращает склады с фильтром по городу и активности.
func (s *Service) ListWarehouses(ctx context.Context, filter WarehouseFilter, page, limit int) (*WarehouseListOutput, error) {
	const op = "service.warehouse.ListWarehouses"

	ctxTimeout, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	result, err := s.repo.ListWarehouses(ctxTimeout, filter, page, limit)
	if err != nil {
		return nil, fmt.Errorf("%s: list warehouses: %w", op, err)
	}

	return toWarehouseListOutput(result), nil
}

// GetWarehouseDetail возвращает склад со всеми его температурными зонами
// и принимаемыми категориями.
func (s *Service) GetWarehouseDetail(ctx context.Context, id uuid.UUID) (*WarehouseDetailOutput, error) {
	const op = "service.warehouse.GetWarehouseDetail"

	ctxTimeout, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	w, err := s.repo.GetWarehouseByID(ctxTimeout, id)
	if err != nil {
		if errors.Is(err, warehousemodel.ErrWarehouseNotFound) {
			return nil, fmt.Errorf("%s: %w", op, service.ErrWarehouseNotFound)
		}
		return nil, fmt.Errorf("%s: get warehouse by id: %w", op, err)
	}

	zones, err := s.repo.ListZonesByWarehouse(ctxTimeout, id)
	if err != nil {
		return nil, fmt.Errorf("%s: list zones by warehouse: %w", op, err)
	}

	acceptances, err := s.repo.ListAcceptancesByWarehouse(ctxTimeout, id)
	if err != nil {
		return nil, fmt.Errorf("%s: list acceptances by warehouse: %w", op, err)
	}

	return &WarehouseDetailOutput{
		Warehouse:   *toWarehouseOutput(w),
		Zones:       toZoneListOutput(zones),
		Acceptances: toAcceptanceListOutput(acceptances),
	}, nil
}

// ListWarehouseSlots возвращает активные слоты приёмки, начинающиеся в ближайшие days дней.
func (s *Service) ListWarehouseSlots(ctx context.Context, warehouseID uuid.UUID, from time.Time, days int) (*SlotListOutput, error) {
	const op = "service.warehouse.ListWarehouseSlots"

	if days < 1 || days > maxSlotDays {
		return nil, fmt.Errorf("%s: %w", op, service.NewValidationError(map[string]string{
			"days": fmt.Sprintf("must be between 1 and %d", maxSlotDays),
		}))
	}

	ctxTimeout, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	if _, err := s.repo.GetWarehouseByID(ctxTimeout, warehouseID); err != nil {
		if errors.Is(err, warehousemodel.ErrWarehouseNotFound) {
			return nil, fmt.Errorf("%s: %w", op, service.ErrWarehouseNotFound)
		}
		return nil, fmt.Errorf("%s: get warehouse by id: %w", op, err)
	}

	slots, err := s.repo.ListSlots(ctxTimeout, warehouseID, from, from.AddDate(0, 0, days))
	if err != nil {
		return nil, fmt.Errorf("%s: list slots: %w", op, err)
	}

	return toSlotListOutput(slots), nil
}

// GetWarehouseCapacity — текущая вместимость склада: суммарная и по зонам.
// Сумма считается по всем зонам склада, free = total - used.
func (s *Service) GetWarehouseCapacity(ctx context.Context, warehouseID uuid.UUID) (*WarehouseCapacityOutput, error) {
	const op = "service.warehouse.GetWarehouseCapacity"

	ctxTimeout, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	if _, err := s.repo.GetWarehouseByID(ctxTimeout, warehouseID); err != nil {
		if errors.Is(err, warehousemodel.ErrWarehouseNotFound) {
			return nil, fmt.Errorf("%s: %w", op, service.ErrWarehouseNotFound)
		}
		return nil, fmt.Errorf("%s: get warehouse by id: %w", op, err)
	}

	zones, err := s.repo.ListZonesByWarehouse(ctxTimeout, warehouseID)
	if err != nil {
		return nil, fmt.Errorf("%s: list zones by warehouse: %w", op, err)
	}

	output := &WarehouseCapacityOutput{
		WarehouseID: warehouseID,
		Zones:       make([]ZoneCapacityOutput, 0, len(zones)),
	}

	for _, z := range zones {
		output.TotalCapacity = round2(output.TotalCapacity + z.TotalCapacity)
		output.UsedCapacity = round2(output.UsedCapacity + z.UsedCapacity)
		output.Zones = append(output.Zones, toZoneCapacityOutput(&z))
	}

	output.FreeCapacity = round2(output.TotalCapacity - output.UsedCapacity)

	return output, nil
}

// AddZone добавляет температурную зону склада. WAREHOUSE-менеджер склада или администратор.
func (s *Service) AddZone(ctx context.Context, warehouseID uuid.UUID, input CreateZoneInput) (*ZoneOutput, error) {
	const op = "service.warehouse.AddZone"

	user, ok := auth.UserFromContext(ctx)
	if !ok {
		return nil, fmt.Errorf("%s: %w", op, service.ErrForbidden)
	}

	ctxTimeout, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	if _, err := s.authorizeManage(ctxTimeout, user, warehouseID); err != nil {
		return nil, fmt.Errorf("%s: %w", op, err)
	}

	zone, err := zonemodel.NewZone(
		warehouseID,
		input.TemperatureZone,
		input.TemperatureMin,
		input.TemperatureMax,
		input.HumidityMin,
		input.HumidityMax,
		input.TotalCapacity,
	)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", op, zoneValidationError(err))
	}

	created, err := s.repo.CreateZone(ctxTimeout, *zone)
	if err != nil {
		switch {
		case errors.Is(err, zonemodel.ErrZoneAlreadyExists):
			return nil, fmt.Errorf("%s: %w", op, service.ErrZoneAlreadyExists)
		case errors.Is(err, warehousemodel.ErrWarehouseNotFound):
			return nil, fmt.Errorf("%s: %w", op, service.ErrWarehouseNotFound)
		}
		return nil, fmt.Errorf("%s: create zone: %w", op, err)
	}

	return toZoneOutput(created), nil
}

// AddCategoryAcceptance разрешает складу принимать категорию товаров в заданной зоне.
// WAREHOUSE-менеджер склада или администратор.
func (s *Service) AddCategoryAcceptance(ctx context.Context, warehouseID uuid.UUID, input CreateAcceptanceInput) (*AcceptanceOutput, error) {
	const op = "service.warehouse.AddCategoryAcceptance"

	user, ok := auth.UserFromContext(ctx)
	if !ok {
		return nil, fmt.Errorf("%s: %w", op, service.ErrForbidden)
	}

	ctxTimeout, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	if _, err := s.authorizeManage(ctxTimeout, user, warehouseID); err != nil {
		return nil, fmt.Errorf("%s: %w", op, err)
	}

	zone, err := s.repo.GetZoneByID(ctxTimeout, input.ZoneID)
	if err != nil {
		if errors.Is(err, zonemodel.ErrZoneNotFound) {
			return nil, fmt.Errorf("%s: %w", op, service.ErrZoneNotFound)
		}
		return nil, fmt.Errorf("%s: get zone by id: %w", op, err)
	}
	// Зона другого склада для этого endpoint не существует — не раскрываем её.
	if zone.WarehouseID != warehouseID {
		return nil, fmt.Errorf("%s: %w", op, service.ErrZoneNotFound)
	}

	// zone.temperature_zone должен совпадать с заявленным в acceptance (CHECK с подзапросом
	// в PostgreSQL невозможен — проверяем здесь).
	if zone.TemperatureZone != input.TemperatureZone {
		return nil, fmt.Errorf("%s: %w", op, service.NewValidationError(map[string]string{
			"temperature_zone": "does not match zone temperature zone",
		}))
	}

	acceptance, err := acceptancemodel.NewAcceptance(warehouseID, zone.ID, input.CategoryID, zone.TemperatureZone)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", op, acceptanceValidationError(err))
	}

	created, err := s.repo.CreateAcceptance(ctxTimeout, *acceptance)
	if err != nil {
		switch {
		case errors.Is(err, acceptancemodel.ErrAcceptanceAlreadyExists):
			return nil, fmt.Errorf("%s: %w", op, service.ErrAcceptanceAlreadyExists)
		case errors.Is(err, zonemodel.ErrZoneNotFound):
			return nil, fmt.Errorf("%s: %w", op, service.ErrZoneNotFound)
		}
		return nil, fmt.Errorf("%s: create acceptance: %w", op, err)
	}

	return toAcceptanceOutput(created), nil
}

// CreateSlot создаёт слот приёмки FBO. WAREHOUSE-менеджер склада или администратор.
func (s *Service) CreateSlot(ctx context.Context, warehouseID uuid.UUID, input CreateSlotInput) (*SlotOutput, error) {
	const op = "service.warehouse.CreateSlot"

	user, ok := auth.UserFromContext(ctx)
	if !ok {
		return nil, fmt.Errorf("%s: %w", op, service.ErrForbidden)
	}

	ctxTimeout, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	if _, err := s.authorizeManage(ctxTimeout, user, warehouseID); err != nil {
		return nil, fmt.Errorf("%s: %w", op, err)
	}

	if input.ZoneID != nil {
		zone, err := s.repo.GetZoneByID(ctxTimeout, *input.ZoneID)
		if err != nil {
			if errors.Is(err, zonemodel.ErrZoneNotFound) {
				return nil, fmt.Errorf("%s: %w", op, service.ErrZoneNotFound)
			}
			return nil, fmt.Errorf("%s: get zone by id: %w", op, err)
		}
		if zone.WarehouseID != warehouseID {
			return nil, fmt.Errorf("%s: %w", op, service.ErrZoneNotFound)
		}
	}

	slot, err := slotmodel.NewSlot(warehouseID, input.ZoneID, input.StartTime, input.EndTime, input.MaxCapacity)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", op, slotValidationError(err))
	}

	created, err := s.repo.CreateSlot(ctxTimeout, *slot)
	if err != nil {
		if errors.Is(err, warehousemodel.ErrWarehouseNotFound) {
			return nil, fmt.Errorf("%s: %w", op, service.ErrWarehouseNotFound)
		}
		return nil, fmt.Errorf("%s: create slot: %w", op, err)
	}

	return toSlotOutput(created), nil
}

// authorizeManage загружает склад и проверяет право пользователя им управлять.
func (s *Service) authorizeManage(ctx context.Context, user auth.User, warehouseID uuid.UUID) (*warehousemodel.Warehouse, error) {
	w, err := s.repo.GetWarehouseByID(ctx, warehouseID)
	if err != nil {
		if errors.Is(err, warehousemodel.ErrWarehouseNotFound) {
			return nil, service.ErrWarehouseNotFound
		}
		return nil, fmt.Errorf("get warehouse by id: %w", err)
	}

	if !auth.CanManageWarehouse(user, w.CompanyID) {
		return nil, service.ErrForbidden
	}

	return w, nil
}

// --- Ошибки модели → ValidationError ---

func zoneValidationError(err error) error {
	switch {
	case errors.Is(err, zonemodel.ErrInvalidTemperatureZone):
		return service.NewValidationError(map[string]string{"temperature_zone": "invalid value"})
	case errors.Is(err, zonemodel.ErrInvalidTemperatureRange):
		return service.NewValidationError(map[string]string{"temperature_min": "must be less than or equal to temperature_max"})
	case errors.Is(err, zonemodel.ErrInvalidHumidityRange):
		return service.NewValidationError(map[string]string{"humidity_min": "must be less than or equal to humidity_max"})
	case errors.Is(err, zonemodel.ErrInvalidCapacity):
		return service.NewValidationError(map[string]string{"total_capacity": "must be greater than zero"})
	}

	return err
}

func acceptanceValidationError(err error) error {
	switch {
	case errors.Is(err, acceptancemodel.ErrZoneIDIsRequired):
		return service.NewValidationError(map[string]string{"zone_id": "field is required"})
	case errors.Is(err, acceptancemodel.ErrCategoryIDIsRequired):
		return service.NewValidationError(map[string]string{"category_id": "field is required"})
	case errors.Is(err, acceptancemodel.ErrInvalidTemperatureZone):
		return service.NewValidationError(map[string]string{"temperature_zone": "invalid value"})
	}

	return err
}

func slotValidationError(err error) error {
	switch {
	case errors.Is(err, slotmodel.ErrInvalidTimeRange):
		return service.NewValidationError(map[string]string{"end_time": "must be after start_time"})
	case errors.Is(err, slotmodel.ErrInvalidCapacity):
		return service.NewValidationError(map[string]string{"max_capacity": "must be greater than zero"})
	}

	return err
}

// round2 округляет до сотых — вместимость хранится в NUMERIC(12,2).
func round2(v float64) float64 {
	return math.Round(v*100) / 100
}
