// Package grpcserver exposes the Auth service over gRPC and maps domain errors to gRPC codes.
package grpcserver

import (
	"context"
	"errors"
	"log"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	authv1 "github.com/DITLEKS/GO_Project/auth/auth/v1"
	"github.com/DITLEKS/GO_Project/auth/internal/domain"
	"github.com/DITLEKS/GO_Project/auth/internal/service"
)

// Authenticator is the part of service.Service used here.
type Authenticator interface {
	Register(ctx context.Context, email, password string) (service.Session, error)
	Login(ctx context.Context, email, password string) (service.Session, error)
}

type Server struct {
	authv1.UnimplementedAuthServiceServer
	svc Authenticator
}

func New(svc Authenticator) *Server { return &Server{svc: svc} }

// ToStatus: validation -> InvalidArgument, taken email -> AlreadyExists,
// bad credentials -> Unauthenticated, anything else -> Internal (details only in the log).
func ToStatus(op string, err error) error {
	var invalid *domain.ValidationError
	switch {
	case err == nil:
		return nil
	case errors.As(err, &invalid):
		return status.Error(codes.InvalidArgument, invalid.Error())
	case errors.Is(err, domain.ErrEmailTaken):
		return status.Error(codes.AlreadyExists, domain.ErrEmailTaken.Error())
	case errors.Is(err, domain.ErrInvalidCredentials):
		return status.Error(codes.Unauthenticated, domain.ErrInvalidCredentials.Error())
	case errors.Is(err, context.DeadlineExceeded):
		return status.Error(codes.DeadlineExceeded, "deadline exceeded")
	case errors.Is(err, context.Canceled):
		return status.Error(codes.Canceled, "request cancelled")
	default:
		log.Printf("grpc %s: internal error: %v", op, err)
		return status.Error(codes.Internal, "internal error")
	}
}

func (s *Server) Register(ctx context.Context, req *authv1.Credentials) (*authv1.AuthResponse, error) {
	sess, err := s.svc.Register(ctx, req.GetEmail(), req.GetPassword())
	if err != nil {
		return nil, ToStatus("Register", err)
	}
	return toResponse(sess), nil
}

func (s *Server) Login(ctx context.Context, req *authv1.Credentials) (*authv1.AuthResponse, error) {
	sess, err := s.svc.Login(ctx, req.GetEmail(), req.GetPassword())
	if err != nil {
		return nil, ToStatus("Login", err)
	}
	return toResponse(sess), nil
}

func toResponse(s service.Session) *authv1.AuthResponse {
	return &authv1.AuthResponse{UserId: s.UserID, Email: s.Email, AccessToken: s.AccessToken, ExpiresAt: s.ExpiresAt.Unix()}
}
