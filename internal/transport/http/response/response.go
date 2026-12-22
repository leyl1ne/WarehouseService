package response

import (
	"errors"
	"io"
	"net/http"
	"regexp"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/go-playground/validator/v10"

	"github.com/leyl1ne/WarehouseService/internal/service"
)

type Error struct {
	Message string `json:"message"`
}

type ErrorResponse struct {
	Error Error `json:"error"`
}

type ValidationErrorResponse struct {
	Error  Error             `json:"error"`
	Fields map[string]string `json:"fields"`
}

func WriteError(c *gin.Context, status int, msg string) {
	c.JSON(status, ErrorResponse{
		Error: Error{
			Message: msg,
		},
	})
}

func WriteErrorAbort(c *gin.Context, status int, msg string) {
	c.AbortWithStatusJSON(status, ErrorResponse{
		Error: Error{
			Message: msg,
		},
	})
}

func WriteInternalServerError(c *gin.Context) {
	WriteError(c, http.StatusInternalServerError, "internal server error")
}

func WriteServiceValidationError(c *gin.Context, ve service.ValidationError) {
	ValidationError(c, ve.Fields)
}

func WriteBindError(c *gin.Context, err error) {
	var ve validator.ValidationErrors

	switch {
	case errors.Is(err, io.EOF):
		WriteError(c, http.StatusBadRequest, "request body is empty")
		return
	case errors.As(err, &ve):
		ValidationError(c, formatValidationErrors(ve))
		return
	default:
		WriteError(c, http.StatusBadRequest, "invalid request body")
		return
	}
}

func ValidationError(c *gin.Context, validationErr map[string]string) {
	c.JSON(http.StatusUnprocessableEntity, ValidationErrorResponse{
		Error: Error{
			Message: "validation failed",
		},
		Fields: validationErr,
	})
}

var namespacePartRe = regexp.MustCompile(`^([A-Za-z]+)((?:\[\d+\])*)$`)

// formatValidationErrors converts validator errors into a map keyed by the wire name
// of the field. Nested fields keep their path, e.g. "items[0].product_id".
func formatValidationErrors(ve validator.ValidationErrors) map[string]string {
	errorsMap := make(map[string]string, len(ve))

	for _, fe := range ve {
		errorsMap[fieldKey(fe)] = validationMessage(fe)
	}

	return errorsMap
}

// fieldKey builds the wire path of a failed field: the leaf name comes from the json/form
// tag (registered via validator.RegisterTagNameFunc), intermediate struct fields are
// converted to snake_case with their indexes preserved.
func fieldKey(fe validator.FieldError) string {
	// Namespace looks like "CreateIntakeRequestRequest.Items[0].ProductID".
	parts := strings.Split(fe.Namespace(), ".")
	if len(parts) < 2 {
		return fe.Field()
	}

	var key strings.Builder

	for _, part := range parts[1 : len(parts)-1] {
		match := namespacePartRe.FindStringSubmatch(part)
		if match == nil {
			key.WriteString(strings.ToLower(part))
		} else {
			key.WriteString(toSnakeCase(match[1]))
			key.WriteString(match[2])
		}

		key.WriteString(".")
	}

	key.WriteString(fe.Field())

	return key.String()
}

func toSnakeCase(name string) string {
	var b strings.Builder

	for i, r := range name {
		if r >= 'A' && r <= 'Z' {
			if i > 0 {
				b.WriteByte('_')
			}

			b.WriteRune(r + ('a' - 'A'))

			continue
		}

		b.WriteRune(r)
	}

	return b.String()
}

func validationMessage(fe validator.FieldError) string {
	switch fe.Tag() {
	case "required":
		return "field is required"
	case "min":
		return "too short or below minimum"
	case "max":
		return "too long or above maximum"
	case "gt":
		if fe.Param() == "0" {
			return "must be greater than zero"
		}

		return "must be greater than " + fe.Param()
	case "gte":
		if fe.Param() == "0" {
			return "must be greater than or equal to zero"
		}

		return "must be greater than or equal to " + fe.Param()
	case "lt":
		if fe.Param() == "0" {
			return "must be less than zero"
		}

		return "must be less than " + fe.Param()
	case "lte":
		if fe.Param() == "0" {
			return "must be less than or equal to zero"
		}

		return "must be less than or equal to " + fe.Param()
	case "oneof":
		return "invalid value"
	case "datetime":
		return "invalid date format, expected YYYY-MM-DD"
	case "uuid":
		return "invalid uuid"
	default:
		return "invalid value"
	}
}
