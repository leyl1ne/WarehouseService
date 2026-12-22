package fulfillment

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sort"
	"time"

	"github.com/google/uuid"

	zonemodel "github.com/leyl1ne/WarehouseService/internal/model/zone"
	"github.com/leyl1ne/WarehouseService/internal/service"
)

type Service struct {
	repo     Repository
	products ProductProvider
}

func NewService(repo Repository, products ProductProvider) *Service {
	return &Service{
		repo:     repo,
		products: products,
	}
}

// FindWarehousesForProduct подбирает склады под один товар. Вызывается OrderService
// при checkout и REST-хендлером find-warehouses. Возвращает склады, у которых есть активная
// зона с нужной температурой, принимается категория товара и свободной вместимости не меньше
// quantity. Сортировка — по расстоянию (если переданы координаты) или по free_capacity DESC.
func (s *Service) FindWarehousesForProduct(ctx context.Context, input FindWarehousesForProductInput) ([]Suggestion, error) {
	const op = "service.fulfillment.FindWarehousesForProduct"

	switch {
	case input.ProductID == uuid.Nil:
		return nil, fmt.Errorf("%s: %w", op, service.NewValidationError(map[string]string{
			"product_id": "field is required",
		}))
	case input.Quantity <= 0:
		return nil, fmt.Errorf("%s: %w", op, service.NewValidationError(map[string]string{
			"quantity": "must be greater than zero",
		}))
	case input.RequiredZone != nil && !input.RequiredZone.Valid():
		return nil, fmt.Errorf("%s: %w", op, service.NewValidationError(map[string]string{
			"temperature_zone": "invalid value",
		}))
	}

	return s.findWarehouses(ctx, op, []ItemNeed{
		{
			ProductID:       input.ProductID,
			Quantity:        input.Quantity,
			TemperatureZone: input.RequiredZone,
		},
	}, input.Location, func(int) string { return "temperature_zone" })
}

// FindWarehousesForItems подбирает склады, способные принять ВСЕ позиции (FBO-заявка).
// По одной записи на каждую нужную температурную зону склада; записи сгруппированы по складу.
func (s *Service) FindWarehousesForItems(ctx context.Context, items []ItemNeed, location *Location) ([]Suggestion, error) {
	const op = "service.fulfillment.FindWarehousesForItems"

	return s.findWarehouses(ctx, op, items, location, func(i int) string {
		return fmt.Sprintf("items[%d].temperature_zone", i)
	})
}

func (s *Service) findWarehouses(
	ctx context.Context,
	op string,
	items []ItemNeed,
	location *Location,
	zoneField func(i int) string,
) ([]Suggestion, error) {
	if len(items) == 0 {
		return nil, fmt.Errorf("%s: %w", op, service.ErrBadRequest)
	}

	if err := validateLocation(location); err != nil {
		return nil, fmt.Errorf("%s: %w", op, err)
	}

	ctxTimeout, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	needs, err := s.resolveNeeds(ctxTimeout, items, zoneField)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", op, err)
	}

	demands := groupByZone(needs)

	// zoneMatches[zi] — зоны-кандидаты, способные принять весь спрос своей температурной зоны.
	zoneMatches := make([]map[uuid.UUID]*candidate, 0, len(demands))
	// ranks — лучшая позиция склада среди всех зон; сюда попадают только склады,
	// подошедшие по каждой зоне.
	ranks := make(map[uuid.UUID]int)

	for zi, d := range demands {
		cands, err := s.loadCandidates(ctxTimeout, d)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", op, err)
		}
		sortCandidates(cands, location)

		matches := make(map[uuid.UUID]*candidate, len(cands))
		for _, c := range cands {
			if round2(c.remaining) >= round2(d.total) && acceptsAll(c, d) {
				matches[c.info.WarehouseID] = c
			}
		}

		if len(matches) == 0 {
			return []Suggestion{}, nil
		}

		zoneMatches = append(zoneMatches, matches)

		if zi == 0 {
			for id, c := range matches {
				ranks[id] = c.rank
			}

			continue
		}

		for id := range ranks {
			c, ok := matches[id]
			if !ok {
				delete(ranks, id)

				continue
			}

			if c.rank < ranks[id] {
				ranks[id] = c.rank
			}
		}

		if len(ranks) == 0 {
			return []Suggestion{}, nil
		}
	}

	ids := make([]uuid.UUID, 0, len(ranks))
	for id := range ranks {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool {
		if ranks[ids[i]] != ranks[ids[j]] {
			return ranks[ids[i]] < ranks[ids[j]]
		}

		return ids[i].String() < ids[j].String()
	})

	suggestions := make([]Suggestion, 0, len(ids)*len(zoneMatches))
	for _, id := range ids {
		for _, matches := range zoneMatches {
			c := matches[id]
			suggestions = append(suggestions, toSuggestion(c.info, c.distance))
		}
	}

	return suggestions, nil
}

// FindWarehousesForOrder подбирает набор складов для выполнения всего заказа.
// Склады набираются жадно: на каждом шаге берётся склад, способный покрыть больше всего
// ещё не размещённых групп товаров; при нехватке вместимости позиция дробится между складами.
// То, что разместить не удалось, возвращается в Unfulfillable с причиной.
func (s *Service) FindWarehousesForOrder(ctx context.Context, input FindWarehousesForOrderInput) (*OrderPlan, error) {
	const op = "service.fulfillment.FindWarehousesForOrder"

	if len(input.Items) == 0 {
		return nil, fmt.Errorf("%s: %w", op, service.ErrBadRequest)
	}

	if err := validateLocation(input.Location); err != nil {
		return nil, fmt.Errorf("%s: %w", op, err)
	}

	for i, item := range input.Items {
		switch {
		case item.ProductID == uuid.Nil:
			return nil, fmt.Errorf("%s: %w", op, service.NewValidationError(map[string]string{
				fmt.Sprintf("items[%d].product_id", i): "field is required",
			}))
		case item.Quantity <= 0:
			return nil, fmt.Errorf("%s: %w", op, service.NewValidationError(map[string]string{
				fmt.Sprintf("items[%d].quantity", i): "must be greater than zero",
			}))
		case item.TemperatureZone != nil && !item.TemperatureZone.Valid():
			return nil, fmt.Errorf("%s: %w", op, service.NewValidationError(map[string]string{
				fmt.Sprintf("items[%d].required_zone", i): "invalid value",
			}))
		}
	}

	ctxTimeout, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	needs, err := s.resolveNeeds(ctxTimeout, input.Items, func(i int) string {
		return fmt.Sprintf("items[%d].required_zone", i)
	})
	if err != nil {
		return nil, fmt.Errorf("%s: %w", op, err)
	}

	a := newAllocation(needs)

	for _, d := range groupByZone(needs) {
		cands, err := s.loadCandidates(ctxTimeout, d)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", op, err)
		}
		sortCandidates(cands, input.Location)

		a.distribute(d, cands)
	}

	a.finish()

	return a.plan, nil
}

// ---------------------------------------------------------------------------
// Внутренние структуры подбора
// ---------------------------------------------------------------------------

// resolvedNeed — позиция с подтверждёнными категорией и зоной хранения.
type resolvedNeed struct {
	ProductID  uuid.UUID
	Quantity   float64
	CategoryID *uuid.UUID
	Zone       zonemodel.TemperatureZone
}

// resolveNeeds подтягивает карточки товаров и фиксирует для каждой позиции категорию
// и температурную зону. Зона берётся из storage_requirements товара; заявленная в позиции
// зона должна с ней совпадать (scenario 2.7).
func (s *Service) resolveNeeds(ctx context.Context, items []ItemNeed, zoneField func(i int) string) ([]resolvedNeed, error) {
	products := make(map[uuid.UUID]*ProductInfo, len(items))
	needs := make([]resolvedNeed, 0, len(items))

	for i, item := range items {
		if item.ProductID == uuid.Nil || item.Quantity <= 0 {
			return nil, service.ErrBadRequest
		}

		product, ok := products[item.ProductID]
		if !ok {
			p, err := s.products.GetProduct(ctx, item.ProductID)
			if err != nil {
				if errors.Is(err, service.ErrProductNotFound) {
					return nil, fmt.Errorf("get product %s: %w", item.ProductID, service.ErrProductNotFound)
				}
				return nil, fmt.Errorf("get product %s: %w", item.ProductID, err)
			}

			products[item.ProductID] = p
			product = p
		}

		zone := product.TemperatureZone
		if item.TemperatureZone != nil {
			if zone != "" && zone != *item.TemperatureZone {
				return nil, service.NewValidationError(map[string]string{
					zoneField(i): "does not match product storage requirements",
				})
			}

			zone = *item.TemperatureZone
		}

		if zone == "" {
			return nil, service.NewValidationError(map[string]string{
				zoneField(i): "product has no storage requirements",
			})
		}

		needs = append(needs, resolvedNeed{
			ProductID:  item.ProductID,
			Quantity:   item.Quantity,
			CategoryID: product.CategoryID,
			Zone:       zone,
		})
	}

	return needs, nil
}

func validateLocation(location *Location) error {
	if location != nil && (math.Abs(location.Lat) > 90 || math.Abs(location.Lon) > 180) {
		return service.NewValidationError(map[string]string{
			"buyer_lat": "latitude must be in [-90, 90], longitude in [-180, 180]",
		})
	}

	return nil
}

// demandGroup — спрос одной категории в одной температурной зоне.
// categoryID == uuid.Nil — товары без категории (фильтр по acceptance для них не применяется).
type demandGroup struct {
	categoryID uuid.UUID

	order    []uuid.UUID           // порядок товаров
	products map[uuid.UUID]float64 // product_id → количество
}

// zoneDemand — суммарный спрос по одной температурной зоне.
type zoneDemand struct {
	zone   zonemodel.TemperatureZone
	groups []*demandGroup
	total  float64
}

// groupByZone собирает позиции в спрос по зонам и категориям. Порядок зон, групп и товаров —
// по первому появлению, чтобы результат подбора был детерминированным.
func groupByZone(needs []resolvedNeed) []*zoneDemand {
	demands := make([]*zoneDemand, 0)
	byZone := make(map[zonemodel.TemperatureZone]*zoneDemand)

	for _, n := range needs {
		d := byZone[n.Zone]
		if d == nil {
			d = &zoneDemand{zone: n.Zone}
			byZone[n.Zone] = d
			demands = append(demands, d)
		}

		categoryID := uuid.Nil
		if n.CategoryID != nil {
			categoryID = *n.CategoryID
		}

		var group *demandGroup
		for _, g := range d.groups {
			if g.categoryID == categoryID {
				group = g

				break
			}
		}
		if group == nil {
			group = &demandGroup{
				categoryID: categoryID,
				products:   make(map[uuid.UUID]float64),
			}
			d.groups = append(d.groups, group)
		}

		if _, ok := group.products[n.ProductID]; !ok {
			group.order = append(group.order, n.ProductID)
		}
		group.products[n.ProductID] += n.Quantity
		d.total += n.Quantity
	}

	return demands
}

// candidate — зона склада-кандидата с набором групп спроса, которые она принимает.
type candidate struct {
	info ZoneCandidate

	accepts map[uuid.UUID]struct{}

	// remaining — ещё не распределённая вместимость зоны.
	remaining float64

	// distance nil — координаты не переданы или у склада нет координат.
	distance *float64

	// rank — позиция в отсортированном списке кандидатов зоны.
	rank int
}

func (c *candidate) acceptsGroup(g *demandGroup) bool {
	_, ok := c.accepts[g.categoryID]

	return ok
}

func acceptsAll(c *candidate, d *zoneDemand) bool {
	for _, g := range d.groups {
		if !c.acceptsGroup(g) {
			return false
		}
	}

	return true
}

// loadCandidates загружает по одной группе спроса список зон, которые её принимают,
// и собирает их в единый список кандидатов зоны с отметками, какие группы каждый принимает.
func (s *Service) loadCandidates(ctx context.Context, d *zoneDemand) ([]*candidate, error) {
	byZone := make(map[uuid.UUID]*candidate)
	order := make([]*candidate, 0)

	for _, g := range d.groups {
		filter := ZoneCandidateFilter{TemperatureZone: d.zone}
		if g.categoryID != uuid.Nil {
			filter.CategoryIDs = []uuid.UUID{g.categoryID}
		}

		list, err := s.repo.ListZoneCandidates(ctx, filter)
		if err != nil {
			return nil, fmt.Errorf("list zone candidates: %w", err)
		}

		for _, c := range list {
			if c.FreeCapacity <= 0 {
				continue
			}

			cand, ok := byZone[c.ZoneID]
			if !ok {
				cand = &candidate{
					info:      c,
					accepts:   make(map[uuid.UUID]struct{}),
					remaining: c.FreeCapacity,
				}
				byZone[c.ZoneID] = cand
				order = append(order, cand)
			}

			cand.accepts[g.categoryID] = struct{}{}
		}
	}

	return order, nil
}

// sortCandidates упорядочивает кандидатов: по расстоянию, если известна точка покупателя,
// иначе — по свободной вместимости (DESC). Кандидаты без координат идут после тех, у кого
// они есть.
func sortCandidates(cands []*candidate, location *Location) {
	if location != nil {
		for _, c := range cands {
			if c.info.Latitude != nil && c.info.Longitude != nil {
				distance := round2(DistanceKm(location.Lat, location.Lon, *c.info.Latitude, *c.info.Longitude))
				c.distance = &distance
			}
		}

		sort.SliceStable(cands, func(i, j int) bool {
			switch {
			case cands[i].distance != nil && cands[j].distance != nil:
				return *cands[i].distance < *cands[j].distance
			case cands[i].distance != nil:
				return true
			case cands[j].distance != nil:
				return false
			}

			return false
		})
	} else {
		sort.SliceStable(cands, func(i, j int) bool {
			return cands[i].remaining > cands[j].remaining
		})
	}

	for i := range cands {
		cands[i].rank = i
	}
}

// allocation — накапливаемый результат размещения заказа по складам.
type allocation struct {
	plan *OrderPlan

	requested map[uuid.UUID]float64 // product_id → сколько всего просят

	unfulfilled map[uuid.UUID]float64 // product_id → сколько не разместилось
	reasons     map[uuid.UUID]string  // product_id → причина

	warehouses map[uuid.UUID]struct{} // склады, попавшие в план

	needs []resolvedNeed // исходные позиции — для порядка вывода unfulfillable
}

func newAllocation(needs []resolvedNeed) *allocation {
	requested := make(map[uuid.UUID]float64, len(needs))
	for _, n := range needs {
		requested[n.ProductID] = round2(requested[n.ProductID] + n.Quantity)
	}

	return &allocation{
		plan: &OrderPlan{
			Entries:       make([]PlanEntry, 0),
			Unfulfillable: make([]UnfulfillableItem, 0),
		},
		requested:   requested,
		unfulfilled: make(map[uuid.UUID]float64),
		reasons:     make(map[uuid.UUID]string),
		warehouses:  make(map[uuid.UUID]struct{}),
		needs:       needs,
	}
}

// distribute размещает спрос одной температурной зоны по отсортированным кандидатам.
func (a *allocation) distribute(d *zoneDemand, cands []*candidate) {
	// remaining[i][productID] — сколько ещё нужно разместить по i-й группе.
	remaining := make([]map[uuid.UUID]float64, len(d.groups))
	outstanding := len(d.groups)

	for i, g := range d.groups {
		remaining[i] = make(map[uuid.UUID]float64, len(g.products))
		for pid, qty := range g.products {
			remaining[i][pid] = qty
		}
	}

	entryIdx := make(map[uuid.UUID]int)

	for outstanding > 0 {
		// Берём склад, способный покрыть больше всего ещё не закрытых групп;
		// при равенстве — тот, что стоит выше в отсортированном списке.
		var best *candidate
		bestCover := 0

		for _, c := range cands {
			if exhausted(c.remaining) {
				continue
			}

			cover := 0
			for i := range d.groups {
				if !exhaustedGroup(remaining[i]) && c.acceptsGroup(d.groups[i]) {
					cover++
				}
			}

			if cover > bestCover {
				best = c
				bestCover = cover
			}
		}

		if best == nil {
			break
		}

		for i, g := range d.groups {
			if !best.acceptsGroup(g) {
				continue
			}

			for _, pid := range g.order {
				left := remaining[i][pid]
				if exhausted(left) || exhausted(best.remaining) {
					continue
				}

				take := math.Min(left, best.remaining)

				idx, ok := entryIdx[best.info.WarehouseID]
				if !ok {
					idx = len(a.plan.Entries)
					a.plan.Entries = append(a.plan.Entries, PlanEntry{
						WarehouseID:        best.info.WarehouseID,
						WarehouseCompanyID: best.info.WarehouseCompanyID,
						TemperatureZone:    d.zone,
					})
					entryIdx[best.info.WarehouseID] = idx
					a.warehouses[best.info.WarehouseID] = struct{}{}
				}
				a.plan.Entries[idx].Items = append(a.plan.Entries[idx].Items, PlanItem{
					ProductID: pid,
					Quantity:  take,
				})

				remaining[i][pid] -= take
				best.remaining -= take

				if exhausted(remaining[i][pid]) {
					remaining[i][pid] = 0
				}
				if exhausted(best.remaining) {
					best.remaining = 0
				}
			}
		}

		outstanding = 0
		for i := range d.groups {
			if !exhaustedGroup(remaining[i]) {
				outstanding++
			}
		}
	}

	// Что разместить не удалось — фиксируем с причиной.
	for i, g := range d.groups {
		for _, pid := range g.order {
			left := remaining[i][pid]
			if exhausted(left) {
				continue
			}

			a.unfulfilled[pid] = round2(a.unfulfilled[pid] + left)

			if _, ok := a.reasons[pid]; !ok {
				a.reasons[pid] = unfulfillableReason(cands, g)
			}
		}
	}
}

func exhaustedGroup(remaining map[uuid.UUID]float64) bool {
	for _, left := range remaining {
		if !exhausted(left) {
			return false
		}
	}

	return true
}

// unfulfillableReason объясняет, почему группу товаров не удалось разместить в зоне:
// свободной вместимости нет ни у одной зоны, ни один склад не принимает категорию,
// или вместимости принявших складов не хватило.
func unfulfillableReason(cands []*candidate, g *demandGroup) string {
	if len(cands) == 0 {
		return ReasonNoCapacity
	}

	for _, c := range cands {
		if c.acceptsGroup(g) {
			return ReasonNoCapacity
		}
	}

	return ReasonNoWarehouseAcceptsCategory
}

// finish собирает список неразмещённых товаров и флаг consolidatable.
func (a *allocation) finish() {
	reported := make(map[uuid.UUID]struct{})

	for _, n := range a.needs {
		if _, ok := reported[n.ProductID]; ok {
			continue
		}

		left, ok := a.unfulfilled[n.ProductID]
		if !ok || exhausted(left) {
			continue
		}

		reported[n.ProductID] = struct{}{}

		a.plan.Unfulfillable = append(a.plan.Unfulfillable, UnfulfillableItem{
			ProductID:         n.ProductID,
			RequestedQuantity: a.requested[n.ProductID],
			Reason:            a.reasons[n.ProductID],
		})
	}

	a.plan.Consolidatable = len(a.plan.Unfulfillable) == 0 && len(a.warehouses) == 1
}
