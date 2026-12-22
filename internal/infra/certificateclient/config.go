package certificateclient

import "time"

type Config struct {
	Host    string        `yaml:"host"    env:"CERTIFICATE_SERVICE_HOST"`
	Port    int           `yaml:"port"    env:"CERTIFICATE_SERVICE_PORT"`
	Timeout time.Duration `yaml:"timeout" env:"CERTIFICATE_SERVICE_TIMEOUT"`
}
