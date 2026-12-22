package router

import (
	"reflect"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/gin-gonic/gin/binding"
	"github.com/go-playground/validator/v10"

	docshandler "github.com/leyl1ne/WarehouseService/internal/transport/http/handler/docs"
	healthhandler "github.com/leyl1ne/WarehouseService/internal/transport/http/handler/health"
	intakehandler "github.com/leyl1ne/WarehouseService/internal/transport/http/handler/intake"
	warehousehandler "github.com/leyl1ne/WarehouseService/internal/transport/http/handler/warehouse"
	"github.com/leyl1ne/WarehouseService/internal/transport/http/middleware"
	"github.com/leyl1ne/WarehouseService/pkg/httpserver"
	"github.com/leyl1ne/WarehouseService/pkg/logger"
)

func init() {
	// Validation errors are reported with the wire name of the field (json/form tag),
	// e.g. "temperature_zone" instead of the Go field name "TemperatureZone".
	if v, ok := binding.Validator.Engine().(*validator.Validate); ok {
		v.RegisterTagNameFunc(func(fld reflect.StructField) string {
			for _, tag := range []string{"json", "form"} {
				name := strings.SplitN(fld.Tag.Get(tag), ",", 2)[0]
				if name != "" && name != "-" {
					return name
				}
			}
			return fld.Name
		})
	}
}

// Deps holds all collaborators required to build the HTTP router.
// Wire it up at composition root (cmd/.../main.go) and pass to New.
type Handlers struct {
	WarehouseHandler *warehousehandler.Handler
	IntakeHandler    *intakehandler.Handler
	DocsHandler      *docshandler.DocsHandler
	HealthHandler    *healthhandler.HealthHandler
}

func SetupRouter(
	log logger.Logger,
	handlers Handlers,
	cfg httpserver.Config,
) *gin.Engine {
	router := gin.New()

	router.Use(
		gin.Recovery(),
		middleware.LoggerMiddleware(log),
		middleware.ServiceBasicAuthMiddleware(log, cfg.HTTP.BasicAuth),
	)

	// Health check
	router.GET("/health", handlers.HealthHandler.Health())

	// Documentation for api
	router.GET("/docs", handlers.DocsHandler.Redirect())
	router.GET("/swagger", handlers.DocsHandler.UI())
	router.GET("/swagger/api.yaml", handlers.DocsHandler.Spec())

	authorized := router.Group("")
	authorized.Use(middleware.ExtractHeadersMiddleware(log))
	{
		// ---- Warehouses (lookup для продавцов и покупателей) ---------------
		authorized.GET("/warehouses", handlers.WarehouseHandler.ListWarehouses())

		authorized.GET("/warehouses/:id", handlers.WarehouseHandler.GetWarehouse())
		authorized.GET("/warehouses/:id/capacity", handlers.WarehouseHandler.GetWarehouseCapacity())
		authorized.GET("/warehouses/:id/slots", handlers.WarehouseHandler.ListWarehouseSlots())

		// ---- Warehouses (управление: WAREHOUSE-менеджеры и админы) ---------
		authorized.POST("/admin/warehouses", handlers.WarehouseHandler.CreateWarehouse())
		authorized.POST("/admin/warehouses/:id/zones", handlers.WarehouseHandler.AddZone())
		authorized.POST("/admin/warehouses/:id/acceptance", handlers.WarehouseHandler.AddCategoryAcceptance())

		// ---- Intake (FBO-заявки на приёмку) ---------------------------------
		authorized.POST("/intake-requests", handlers.IntakeHandler.CreateIntakeRequest())
		authorized.GET("/intake-requests", handlers.IntakeHandler.ListIntakeRequests())

		authorized.GET("/intake-requests/:id", handlers.IntakeHandler.GetIntakeRequest())
		authorized.GET("/intake-requests/:id/find-warehouses", handlers.IntakeHandler.FindWarehouses())

		authorized.POST("/intake-requests/:id/schedule", handlers.IntakeHandler.ScheduleIntake())
		authorized.POST("/intake-requests/:id/confirm", handlers.IntakeHandler.ConfirmIntake())
		authorized.POST("/intake-requests/:id/reject", handlers.IntakeHandler.RejectIntake())
	}

	return router
}
