package httpserver

import (
	"time"

	"github.com/leyl1ne/WarehouseService/pkg/grpcserver"
)

type Config struct {
	HTTP HTTP              `yaml:"http"`
	GRPC grpcserver.Config `yaml:"grpc"`

	GracefulShutdown time.Duration `yaml:"graceful_shutdown" env:"SERVER_GRACEFUL_SHUTDOWN"`
}

type BasicAuth struct {
	Enabled  bool   `yaml:"enabled"  env:"SERVER_HTTP_BASICAUTH_ENABLED"`
	Username string `yaml:"username" env:"SERVER_HTTP_BASICAUTH_USERNAME"`
	Password string `yaml:"password" env:"SERVER_HTTP_BASICAUTH_PASSWORD"`
}

type HTTP struct {
	Port         int           `yaml:"port"          env:"SERVER_HTTP_PORT"`
	ReadTimeout  time.Duration `yaml:"read_timeout"  env:"SERVER_HTTP_READ_TIMEOUT"`
	WriteTimeout time.Duration `yaml:"write_timeout" env:"SERVER_HTTP_WRITE_TIMEOUT"`
	IdleTimeout  time.Duration `yaml:"idle_timeout"  env:"SERVER_HTTP_IDLE_TIMEOUT"`

	BasicAuth BasicAuth `yaml:"basic_auth"`
}
