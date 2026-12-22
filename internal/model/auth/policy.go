package auth

import (
	"github.com/google/uuid"
)

// CanCreateWarehouse — создание склада: WAREHOUSE-компания или администратор платформы.
func CanCreateWarehouse(user User) bool {
	if user.Role == RoleAdmin {
		return true
	}

	if user.Role == RoleWarehouse {
		return true
	}

	return false
}

// CanCreateIntakeRequest — FBO-заявку создаёт продавец (или администратор).
func CanCreateIntakeRequest(user User) bool {
	if user.Role == RoleAdmin {
		return true
	}

	if user.Role == RoleSeller {
		return true
	}

	return false
}

// CanViewIntakeRequests — список заявок видят продавцы (свои) и склады (свои).
func CanViewIntakeRequests(user User) bool {
	switch user.Role {
	case RoleAdmin, RoleSeller, RoleWarehouse:
		return true
	}

	return false
}

// OwnsIntakeRequest — заявка принадлежит компании продавца.
func OwnsIntakeRequest(user User, sellerCompanyID uuid.UUID) bool {
	if user.Role == RoleAdmin {
		return true
	}

	if user.Role == RoleSeller {
		return user.CompanyID == sellerCompanyID
	}

	return false
}

// CanAccessWarehouse — доступ к складу (приёмка и просмотр заявок склада):
//   - администратор платформы;
//   - WAREHOUSE-пользователь компании-владельца склада (company_id склада == X-Company-ID).
//
// Пользователи и компании создаются в UserService, отдельного справочника сотрудников нет:
// персонал склада — это WAREHOUSE-пользователи компании-владельца.
func CanAccessWarehouse(user User, warehouseCompanyID uuid.UUID) bool {
	if user.Role == RoleAdmin {
		return true
	}

	return user.Role == RoleWarehouse && user.CompanyID == warehouseCompanyID
}

// CanManageWarehouse — управление складом (зоны, acceptance, слоты). Персонал склада
// совпадает с персоналом компании-владельца, поэтому доступ даёт и право управления.
func CanManageWarehouse(user User, warehouseCompanyID uuid.UUID) bool {
	return CanAccessWarehouse(user, warehouseCompanyID)
}
