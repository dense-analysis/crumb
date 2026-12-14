//go:build !cgo

package main

import (
	"context"
	"errors"
)

// start explains how to enable native inference for a missing embedding.
func (m *embeddings) start(context.Context) error {
	return errors.New("rebuild crumb-eval with CGO_ENABLED=1 for native ONNX inference")
}
