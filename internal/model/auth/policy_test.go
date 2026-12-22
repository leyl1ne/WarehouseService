package auth_test

import (
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"

	"github.com/leyl1ne/WarehouseService/internal/model/auth"
)

func TestRolePolicies(t *testing.T) {
	cases := []struct {
		name                   string
		role                   auth.Role
		canCreateWarehouse     bool
		canCreateIntakeRequest bool
		canViewIntakeRequests  bool
	}{
		{"ADMIN", auth.RoleAdmin, true, true, true},
		{"SELLER", auth.RoleSeller, false, true, true},
		{"WAREHOUSE", auth.RoleWarehouse, true, false, true},
		{"BUYER", auth.RoleBuyer, false, false, false},
		{"LOGISTICS", auth.RoleLogistics, false, false, false},
		{"unknown", auth.Role("courier"), false, false, false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			user := auth.User{ID: uuid.New(), CompanyID: uuid.New(), Role: tc.role}

			assert.Equal(t, tc.canCreateWarehouse, auth.CanCreateWarehouse(user))
			assert.Equal(t, tc.canCreateIntakeRequest, auth.CanCreateIntakeRequest(user))
			assert.Equal(t, tc.canViewIntakeRequests, auth.CanViewIntakeRequests(user))
		})
	}
}

func TestOwnsIntakeRequest(t *testing.T) {
	companyID := uuid.New()

	cases := []struct {
		name            string
		user            auth.User
		sellerCompanyID uuid.UUID
		owns            bool
	}{
		{"seller owns own request", auth.User{Role: auth.RoleSeller, CompanyID: companyID}, companyID, true},
		{"seller of another company", auth.User{Role: auth.RoleSeller, CompanyID: uuid.New()}, companyID, false},
		{"admin sees any request", auth.User{Role: auth.RoleAdmin}, companyID, true},
		{"warehouse user is not an owner", auth.User{Role: auth.RoleWarehouse, CompanyID: companyID}, companyID, false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.owns, auth.OwnsIntakeRequest(tc.user, tc.sellerCompanyID))
		})
	}
}

func TestWarehouseAccessPolicies(t *testing.T) {
	ownerCompanyID := uuid.New()

	cases := []struct {
		name      string
		user      auth.User
		canAccess bool
		canManage bool
	}{
		{"admin without company", auth.User{Role: auth.RoleAdmin}, true, true},
		{"warehouse user of the owning company", auth.User{Role: auth.RoleWarehouse, CompanyID: ownerCompanyID}, true, true},
		{"warehouse user of another company", auth.User{Role: auth.RoleWarehouse, CompanyID: uuid.New()}, false, false},
		{"warehouse user without company", auth.User{Role: auth.RoleWarehouse}, false, false},
		{"seller of the owning company", auth.User{Role: auth.RoleSeller, CompanyID: ownerCompanyID}, false, false},
		{"buyer of the owning company", auth.User{Role: auth.RoleBuyer, CompanyID: ownerCompanyID}, false, false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.canAccess, auth.CanAccessWarehouse(tc.user, ownerCompanyID))
			assert.Equal(t, tc.canManage, auth.CanManageWarehouse(tc.user, ownerCompanyID))
		})
	}
}
