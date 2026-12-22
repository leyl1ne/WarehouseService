package grpcserver

type Config struct {
	Port int `yaml:"port" env:"SERVER_GRPC_PORT"`
}
