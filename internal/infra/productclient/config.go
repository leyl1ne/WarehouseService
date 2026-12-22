package productclient

import "time"

type Config struct {
	Host    string        `yaml:"host"    env:"PRODUCT_SERVICE_HOST"`
	Port    int           `yaml:"port"    env:"PRODUCT_SERVICE_PORT"`
	Timeout time.Duration `yaml:"timeout" env:"PRODUCT_SERVICE_TIMEOUT"`
}
