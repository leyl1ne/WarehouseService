package response_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/gin-gonic/gin/binding"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/leyl1ne/WarehouseService/internal/service"
	"github.com/leyl1ne/WarehouseService/internal/transport/http/response"

	// Регистрирует имена полей из json/form-тегов в валидаторе (router.init).
	_ "github.com/leyl1ne/WarehouseService/internal/transport/http/router"
)

type itemPayload struct {
	ProductID string `json:"product_id" binding:"required,uuid"`
}

type requestPayload struct {
	Items  []itemPayload `json:"items" binding:"required,min=1,dive"`
	ZoneID string        `json:"zone_id" binding:"omitempty,uuid"`
}

type messagePayload struct {
	Name string `json:"name" binding:"required,min=2,max=5"`
	// required здесь намеренно нет: нулевое значение должно доходить до gt.
	Quantity float64 `json:"quantity" binding:"gt=0"`
	Lat      float64 `json:"lat" binding:"gte=-90,lte=90"`
	Zone     string  `json:"zone" binding:"required,oneof=frozen chilled"`
	Date     string  `json:"date" binding:"required,datetime=2006-01-02"`
}

func newContext(rec *httptest.ResponseRecorder) *gin.Context {
	c, _ := gin.CreateTestContext(rec)

	return c
}

// bindValidationErrors валидирует значение так же, как это делают ShouldBindJSON/ShouldBindQuery.
func bindValidationErrors(t *testing.T, value any) error {
	t.Helper()

	err := binding.Validator.ValidateStruct(value)
	require.Error(t, err)

	return err
}

func writeBindError(t *testing.T, err error) *httptest.ResponseRecorder {
	t.Helper()

	gin.SetMode(gin.TestMode)
	rec := httptest.NewRecorder()
	response.WriteBindError(newContext(rec), err)

	return rec
}

func validationFields(t *testing.T, rec *httptest.ResponseRecorder) map[string]string {
	t.Helper()

	assert.Equal(t, http.StatusUnprocessableEntity, rec.Code)

	var body struct {
		response.ErrorResponse
		Fields map[string]string `json:"fields"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
	assert.Equal(t, "validation failed", body.Error.Message)

	return body.Fields
}

// --- WriteBindError ---

func Test_WriteBindError_FieldKeys(t *testing.T) {
	t.Run("nested fields keep their wire path", func(t *testing.T) {
		err := bindValidationErrors(t, requestPayload{
			Items: []itemPayload{{ProductID: "not-a-uuid"}, {}},
		})

		fields := validationFields(t, writeBindError(t, err))

		assert.Equal(t, map[string]string{
			"items[0].product_id": "invalid uuid",
			"items[1].product_id": "field is required",
		}, fields)
	})

	t.Run("empty slice — required is reported first", func(t *testing.T) {
		err := bindValidationErrors(t, requestPayload{})

		fields := validationFields(t, writeBindError(t, err))

		assert.Equal(t, map[string]string{"items": "field is required"}, fields)
	})

	base := messagePayload{Name: "Cold", Quantity: 10, Lat: 55.7, Zone: "frozen", Date: "2026-12-01"}

	for _, tc := range []struct {
		name    string
		mutate  func(p messagePayload) messagePayload
		field   string
		message string
	}{
		{
			name:    "required",
			mutate:  func(p messagePayload) messagePayload { p.Name = ""; return p },
			field:   "name",
			message: "field is required",
		},
		{
			name:    "min",
			mutate:  func(p messagePayload) messagePayload { p.Name = "a"; return p },
			field:   "name",
			message: "too short or below minimum",
		},
		{
			name:    "max",
			mutate:  func(p messagePayload) messagePayload { p.Name = "abcdef"; return p },
			field:   "name",
			message: "too long or above maximum",
		},
		{
			name:    "gt=0",
			mutate:  func(p messagePayload) messagePayload { p.Quantity = 0; return p },
			field:   "quantity",
			message: "must be greater than zero",
		},
		{
			name:    "gte",
			mutate:  func(p messagePayload) messagePayload { p.Lat = -91; return p },
			field:   "lat",
			message: "must be greater than or equal to -90",
		},
		{
			name:    "lte",
			mutate:  func(p messagePayload) messagePayload { p.Lat = 91; return p },
			field:   "lat",
			message: "must be less than or equal to 90",
		},
		{
			name:    "oneof",
			mutate:  func(p messagePayload) messagePayload { p.Zone = "freezing"; return p },
			field:   "zone",
			message: "invalid value",
		},
		{
			name:    "datetime",
			mutate:  func(p messagePayload) messagePayload { p.Date = "01.12.2026"; return p },
			field:   "date",
			message: "invalid date format, expected YYYY-MM-DD",
		},
	} {
		t.Run("message — "+tc.name, func(t *testing.T) {
			err := bindValidationErrors(t, tc.mutate(base))

			fields := validationFields(t, writeBindError(t, err))

			assert.Equal(t, map[string]string{tc.field: tc.message}, fields)
		})
	}
}

func Test_WriteBindError_BadRequests(t *testing.T) {
	t.Run("empty body", func(t *testing.T) {
		rec := writeBindError(t, io.EOF)

		assert.Equal(t, http.StatusBadRequest, rec.Code)
		assert.JSONEq(t, `{"error":{"message":"request body is empty"}}`, rec.Body.String())
	})

	t.Run("malformed json", func(t *testing.T) {
		gin.SetMode(gin.TestMode)
		rec := httptest.NewRecorder()
		c := newContext(rec)
		c.Request = httptest.NewRequest(http.MethodPost, "/intake-requests", bytes.NewReader([]byte(`{"items":`)))
		c.Request.Header.Set("Content-Type", "application/json")

		var payload requestPayload
		err := c.ShouldBindJSON(&payload)
		require.Error(t, err)

		response.WriteBindError(c, err)

		assert.Equal(t, http.StatusBadRequest, rec.Code)
		assert.JSONEq(t, `{"error":{"message":"invalid request body"}}`, rec.Body.String())
	})

	t.Run("unknown error", func(t *testing.T) {
		rec := writeBindError(t, errors.New("boom"))

		assert.Equal(t, http.StatusBadRequest, rec.Code)
		assert.JSONEq(t, `{"error":{"message":"invalid request body"}}`, rec.Body.String())
	})
}

// --- Other writers ---

func Test_WriteServiceValidationError(t *testing.T) {
	gin.SetMode(gin.TestMode)
	rec := httptest.NewRecorder()

	response.WriteServiceValidationError(newContext(rec), service.NewValidationError(map[string]string{
		"items[0].temperature_zone": "does not match product storage requirements",
	}))

	assert.Equal(t, http.StatusUnprocessableEntity, rec.Code)
	assert.JSONEq(t, `{
		"error": {"message": "validation failed"},
		"fields": {"items[0].temperature_zone": "does not match product storage requirements"}
	}`, rec.Body.String())
}

func Test_WriteError(t *testing.T) {
	t.Run("WriteError", func(t *testing.T) {
		gin.SetMode(gin.TestMode)
		rec := httptest.NewRecorder()

		response.WriteError(newContext(rec), http.StatusNotFound, "warehouse not found")

		assert.Equal(t, http.StatusNotFound, rec.Code)
		assert.JSONEq(t, `{"error":{"message":"warehouse not found"}}`, rec.Body.String())
	})

	t.Run("WriteInternalServerError", func(t *testing.T) {
		gin.SetMode(gin.TestMode)
		rec := httptest.NewRecorder()

		response.WriteInternalServerError(newContext(rec))

		assert.Equal(t, http.StatusInternalServerError, rec.Code)
		assert.JSONEq(t, `{"error":{"message":"internal server error"}}`, rec.Body.String())
	})

	t.Run("WriteErrorAbort stops the handler chain", func(t *testing.T) {
		gin.SetMode(gin.TestMode)
		rec := httptest.NewRecorder()
		c := newContext(rec)

		response.WriteErrorAbort(c, http.StatusForbidden, "not forbidden")

		assert.True(t, c.IsAborted())
		assert.JSONEq(t, `{"error":{"message":"not forbidden"}}`, rec.Body.String())
	})
}
