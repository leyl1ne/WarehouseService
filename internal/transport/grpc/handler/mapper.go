package handler

import (
	"sort"
	"strings"

	warehousev1 "github.com/leyl1ne/WarehouseService/api/proto/warehouse/v1"
	zonemodel "github.com/leyl1ne/WarehouseService/internal/model/zone"
	"github.com/leyl1ne/WarehouseService/internal/service"
	fulfillmentservice "github.com/leyl1ne/WarehouseService/internal/service/fulfillment"
)

func toProtoTemperatureZone(z zonemodel.TemperatureZone) warehousev1.TemperatureZone {
	switch z {
	case zonemodel.TemperatureZoneFrozen:
		return warehousev1.TemperatureZone_TEMPERATURE_ZONE_FROZEN
	case zonemodel.TemperatureZoneChilled:
		return warehousev1.TemperatureZone_TEMPERATURE_ZONE_CHILLED
	case zonemodel.TemperatureZoneAmbient:
		return warehousev1.TemperatureZone_TEMPERATURE_ZONE_AMBIENT
	case zonemodel.TemperatureZoneHot:
		return warehousev1.TemperatureZone_TEMPERATURE_ZONE_HOT
	default:
		return warehousev1.TemperatureZone_TEMPERATURE_ZONE_UNSPECIFIED
	}
}

// temperatureZoneFromProto переводит enum контракта в модель. ok=false — неизвестное значение enum.
func temperatureZoneFromProto(z warehousev1.TemperatureZone) (zonemodel.TemperatureZone, bool) {
	zone := zonemodel.TemperatureZone("")

	switch z {
	case warehousev1.TemperatureZone_TEMPERATURE_ZONE_UNSPECIFIED:
		return zone, true
	case warehousev1.TemperatureZone_TEMPERATURE_ZONE_FROZEN:
		zone = zonemodel.TemperatureZoneFrozen
	case warehousev1.TemperatureZone_TEMPERATURE_ZONE_CHILLED:
		zone = zonemodel.TemperatureZoneChilled
	case warehousev1.TemperatureZone_TEMPERATURE_ZONE_AMBIENT:
		zone = zonemodel.TemperatureZoneAmbient
	case warehousev1.TemperatureZone_TEMPERATURE_ZONE_HOT:
		zone = zonemodel.TemperatureZoneHot
	default:
		return zone, false
	}

	return zone, true
}

func toProtoSuggestion(s fulfillmentservice.Suggestion) *warehousev1.WarehouseSuggestion {
	return &warehousev1.WarehouseSuggestion{
		WarehouseId:        s.WarehouseID.String(),
		WarehouseCompanyId: s.WarehouseCompanyID.String(),
		Name:               s.Name,
		Address:            s.Address,
		City:               s.City,
		ZoneId:             s.ZoneID.String(),
		TemperatureZone:    toProtoTemperatureZone(s.TemperatureZone),
		FreeCapacity:       s.FreeCapacity,
		// distance_km — optional: nil, если координаты не переданы.
		DistanceKm: s.DistanceKm,
	}
}

func toProtoPlanEntry(e fulfillmentservice.PlanEntry) *warehousev1.FulfillmentPlanEntry {
	items := make([]*warehousev1.FulfillmentItem, 0, len(e.Items))
	for _, item := range e.Items {
		items = append(items, &warehousev1.FulfillmentItem{
			ProductId: item.ProductID.String(),
			Quantity:  item.Quantity,
		})
	}

	return &warehousev1.FulfillmentPlanEntry{
		WarehouseId:        e.WarehouseID.String(),
		WarehouseCompanyId: e.WarehouseCompanyID.String(),
		Zone:               toProtoTemperatureZone(e.TemperatureZone),
		Items:              items,
	}
}

func toProtoUnfulfillableItem(u fulfillmentservice.UnfulfillableItem) *warehousev1.UnfulfillableItem {
	return &warehousev1.UnfulfillableItem{
		ProductId:         u.ProductID.String(),
		RequestedQuantity: u.RequestedQuantity,
		Reason:            u.Reason,
	}
}

// validationMessage собирает из ValidationError сообщение вида
// "items[0].required_zone: does not match product storage requirements".
func validationMessage(ve service.ValidationError) string {
	keys := make([]string, 0, len(ve.Fields))
	for key := range ve.Fields {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	parts := make([]string, 0, len(keys))
	for _, key := range keys {
		parts = append(parts, key+": "+ve.Fields[key])
	}

	return strings.Join(parts, "; ")
}
