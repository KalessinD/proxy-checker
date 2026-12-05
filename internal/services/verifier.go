package services

import (
	"context"
)

//go:generate mockgen -destination=../mocks/mock_verifier.go -package=mocks proxy-checker/internal/services ProxyVerifier

// ProxyVerifier defines the per-proxy validation contract consumed by the pipeline.
type ProxyVerifier interface {
	Verify(ctx context.Context, proxyAddr string, params *CheckParams) Result
}
