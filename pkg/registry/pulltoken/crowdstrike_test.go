package pulltoken

import (
	"context"
	"testing"
)

func TestCrowdStrike_NilAPIConfigReturnsError(t *testing.T) {
	token, err := CrowdStrike(context.Background(), nil)
	if err == nil {
		t.Fatal("expected an error for a nil API config")
	}
	if token != nil {
		t.Fatalf("expected no token, got %q", token)
	}
}
