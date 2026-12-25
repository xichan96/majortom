package tools

import (
	"context"
	"testing"
)

func TestCallIDContext(t *testing.T) {
	if got := CallIDFromContext(context.Background()); got != "" {
		t.Fatalf("empty context call id = %q", got)
	}
	ctx := WithCallID(context.Background(), " call-1 ")
	if got := CallIDFromContext(ctx); got != "call-1" {
		t.Fatalf("call id = %q, want call-1", got)
	}
}
