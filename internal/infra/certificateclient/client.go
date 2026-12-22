package certificateclient

import (
	"context"
	"fmt"
	"net"
	"strconv"
	"time"

	"github.com/google/uuid"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"

	certificatev1 "github.com/leyl1ne/WarehouseService/api/proto/certificate/v1"
	"github.com/leyl1ne/WarehouseService/internal/service"
	intakeservice "github.com/leyl1ne/WarehouseService/internal/service/intake"
)

// reasonNoResult — CertificateService вернул пустой results. Fail closed:
// отсутствие результата проверкой не считается.
const reasonNoResult = "no_result"

// Client — gRPC-клиент CertificateService (контракт CertificateService/certificate.proto).
// WarehouseService нужен только VerifyCertificate — проверка сертификата при FBO-приёмке.
type Client struct {
	conn    *grpc.ClientConn
	client  certificatev1.CertificateServiceClient
	timeout time.Duration
}

// Проверяем на этапе компиляции, что клиент реализует порт сервисного слоя.
var _ intakeservice.CertificateVerifier = (*Client)(nil)

func New(cfg Config) (*Client, error) {
	const op = "infra.certificateclient.New"

	conn, err := grpc.NewClient(
		net.JoinHostPort(cfg.Host, strconv.Itoa(cfg.Port)),
		grpc.WithTransportCredentials(insecure.NewCredentials()),
	)
	if err != nil {
		return nil, fmt.Errorf("%s: create connection: %w", op, err)
	}

	return &Client{
		conn:    conn,
		client:  certificatev1.NewCertificateServiceClient(conn),
		timeout: cfg.Timeout,
	}, nil
}

func (c *Client) Close() error {
	return c.conn.Close()
}

// VerifyCertificate реализует intakeservice.CertificateVerifier.
// Отрицательный вердикт — это нормальный ответ (Valid=false, Reason поясняет почему);
// ошибка означает только то, что проверку выполнить не удалось.
// Любая ошибка gRPC (сервис недоступен, таймаут) → service.ErrCertificateServiceUnavailable.
func (c *Client) VerifyCertificate(ctx context.Context, certificateID uuid.UUID) (*intakeservice.CertificateVerification, error) {
	const op = "infra.certificateclient.VerifyCertificate"

	ctxTimeout, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()

	resp, err := c.client.VerifyCertificate(ctxTimeout, &certificatev1.VerifyCertificateRequest{
		RequestId:     uuid.NewString(),
		CertificateId: certificateID.String(),
	})
	if err != nil {
		return nil, fmt.Errorf("%s: %s: %w", op, status.Convert(err).Message(), service.ErrCertificateServiceUnavailable)
	}

	verification := &intakeservice.CertificateVerification{
		CertificateID: certificateID,
		Valid:         resp.GetAllValid(),
		Reason:        reasonNoResult,
	}

	// Для одиночного сертификата контракт переиспользует VerificationResultResponse:
	// all_valid зеркалит has_valid_certificate, results содержит ровно одну запись.
	if len(resp.GetResults()) > 0 {
		result := resp.GetResults()[0]

		verification.Valid = verification.Valid && result.GetHasValidCertificate()

		if result.GetReason() != "" {
			verification.Reason = result.GetReason()
		}
	} else {
		verification.Valid = false
	}

	return verification, nil
}
