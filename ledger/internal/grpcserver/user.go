package grpcserver

import (
	"context"
	"strconv"
	"strings"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"github.com/DITLEKS/GO_Project/ledger/internal/domain"
)

// UserMetadataKey is the gRPC metadata key with the id of the authenticated user.
// Gateway validates the JWT and sets it; Ledger is reachable only inside the private network.
const UserMetadataKey = "x-user-id"

// UserInterceptor puts the user id from the request metadata into the context.
// Calls without a valid positive id are rejected, except the standard health checks.
func UserInterceptor(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
	if strings.HasPrefix(info.FullMethod, "/grpc.health.v1.Health/") {
		return handler(ctx, req)
	}
	md, _ := metadata.FromIncomingContext(ctx)
	values := md.Get(UserMetadataKey)
	if len(values) != 1 {
		return nil, status.Error(codes.Unauthenticated, "user id is missing")
	}
	id, err := strconv.ParseInt(values[0], 10, 64)
	if err != nil || id <= 0 {
		return nil, status.Error(codes.Unauthenticated, "user id is invalid")
	}
	return handler(domain.WithUser(ctx, id), req)
}
