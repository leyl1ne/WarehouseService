package certificateclient_test

import (
	"context"
	"net"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	certificatev1 "github.com/leyl1ne/WarehouseService/api/proto/certificate/v1"
	"github.com/leyl1ne/WarehouseService/internal/infra/certificateclient"
	"github.com/leyl1ne/WarehouseService/internal/service"
)

// fakeCertificateServer — CertificateService на время теста: отвечает на VerifyCertificate заглушкой.
type fakeCertificateServer struct {
	certificatev1.UnimplementedCertificateServiceServer

	verifyCertificate func(ctx context.Context, req *certificatev1.VerifyCertificateRequest) (*certificatev1.VerificationResultResponse, error)
}

func (s *fakeCertificateServer) VerifyCertificate(ctx context.Context, req *certificatev1.VerifyCertificateRequest) (*certificatev1.VerificationResultResponse, error) {
	return s.verifyCertificate(ctx, req)
}

// newClient поднимает in-process gRPC-сервер и подключает к нему клиент.
func newClient(
	t *testing.T,
	timeout time.Duration,
	verifyCertificate func(ctx context.Context, req *certificatev1.VerifyCertificateRequest) (*certificatev1.VerificationResultResponse, error),
) *certificateclient.Client {
	t.Helper()

	lis, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)

	srv := grpc.NewServer()
	certificatev1.RegisterCertificateServiceServer(srv, &fakeCertificateServer{verifyCertificate: verifyCertificate})

	go func() {
		_ = srv.Serve(lis)
	}()
	t.Cleanup(srv.Stop)

	addr := lis.Addr().(*net.TCPAddr)

	client, err := certificateclient.New(certificateclient.Config{Host: addr.IP.String(), Port: addr.Port, Timeout: timeout})
	require.NoError(t, err)
	t.Cleanup(func() {
		_ = client.Close()
	})

	return client
}

func Test_Client_VerifyCertificate(t *testing.T) {
	certificateID := uuid.New()

	t.Run("valid certificate", func(t *testing.T) {
		client := newClient(t, time.Second, func(_ context.Context, req *certificatev1.VerifyCertificateRequest) (*certificatev1.VerificationResultResponse, error) {
			assert.Equal(t, certificateID.String(), req.GetCertificateId())
			_, err := uuid.Parse(req.GetRequestId())
			assert.NoError(t, err, "request_id must be a UUID for tracing")

			return &certificatev1.VerificationResultResponse{
				AllValid: true,
				Results: []*certificatev1.ProductVerification{{
					CertificateId:       certificateID.String(),
					HasValidCertificate: true,
					Reason:              "valid",
				}},
			}, nil
		})

		verification, err := client.VerifyCertificate(context.Background(), certificateID)

		require.NoError(t, err)
		assert.Equal(t, certificateID, verification.CertificateID)
		assert.True(t, verification.Valid)
		assert.Equal(t, "valid", verification.Reason)
	})

	for _, tc := range []struct {
		name   string
		reason string
	}{
		{name: "expired", reason: "expired"},
		{name: "revoked", reason: "revoked"},
		{name: "not found", reason: "not_found"},
	} {
		t.Run("invalid certificate — "+tc.name+" is a normal answer, not an error", func(t *testing.T) {
			client := newClient(t, time.Second, func(context.Context, *certificatev1.VerifyCertificateRequest) (*certificatev1.VerificationResultResponse, error) {
				return &certificatev1.VerificationResultResponse{
					AllValid: false,
					Results: []*certificatev1.ProductVerification{{
						CertificateId:       certificateID.String(),
						HasValidCertificate: false,
						Reason:              tc.reason,
					}},
				}, nil
			})

			verification, err := client.VerifyCertificate(context.Background(), certificateID)

			require.NoError(t, err)
			assert.False(t, verification.Valid)
			assert.Equal(t, tc.reason, verification.Reason)
		})
	}

	t.Run("empty results — fail closed", func(t *testing.T) {
		client := newClient(t, time.Second, func(context.Context, *certificatev1.VerifyCertificateRequest) (*certificatev1.VerificationResultResponse, error) {
			return &certificatev1.VerificationResultResponse{AllValid: true}, nil
		})

		verification, err := client.VerifyCertificate(context.Background(), certificateID)

		require.NoError(t, err)
		assert.False(t, verification.Valid)
		assert.Equal(t, "no_result", verification.Reason)
	})

	t.Run("all_valid contradicts the result — the result wins", func(t *testing.T) {
		client := newClient(t, time.Second, func(context.Context, *certificatev1.VerifyCertificateRequest) (*certificatev1.VerificationResultResponse, error) {
			return &certificatev1.VerificationResultResponse{
				AllValid: true,
				Results: []*certificatev1.ProductVerification{{
					CertificateId:       certificateID.String(),
					HasValidCertificate: false,
				}},
			}, nil
		})

		verification, err := client.VerifyCertificate(context.Background(), certificateID)

		require.NoError(t, err)
		assert.False(t, verification.Valid)
		assert.Equal(t, "no_result", verification.Reason)
	})

	for _, tc := range []struct {
		name string
		code codes.Code
	}{
		{name: "not found", code: codes.NotFound},
		{name: "invalid argument", code: codes.InvalidArgument},
		{name: "internal error", code: codes.Internal},
		{name: "service unavailable", code: codes.Unavailable},
		{name: "deadline exceeded", code: codes.DeadlineExceeded},
	} {
		t.Run("grpc error — "+tc.name+" means the check could not be performed", func(t *testing.T) {
			client := newClient(t, time.Second, func(context.Context, *certificatev1.VerifyCertificateRequest) (*certificatev1.VerificationResultResponse, error) {
				return nil, status.Error(tc.code, "upstream failure")
			})

			verification, err := client.VerifyCertificate(context.Background(), certificateID)

			require.ErrorIs(t, err, service.ErrCertificateServiceUnavailable)
			assert.Nil(t, verification)
		})
	}

	t.Run("server does not answer in time", func(t *testing.T) {
		client := newClient(t, 100*time.Millisecond, func(ctx context.Context, _ *certificatev1.VerifyCertificateRequest) (*certificatev1.VerificationResultResponse, error) {
			<-ctx.Done()

			return nil, ctx.Err()
		})

		verification, err := client.VerifyCertificate(context.Background(), certificateID)

		require.ErrorIs(t, err, service.ErrCertificateServiceUnavailable)
		assert.Nil(t, verification)
	})
}
