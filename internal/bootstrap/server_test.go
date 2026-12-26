package bootstrap

import (
	"strings"
	"testing"

	"github.com/alibaba/open-guardrail/internal/config"
)

func TestServeRejectsUnsafeInstanceID(t *testing.T) {
	for _, id := range []string{"bad\r\nX-Injected: yes", "a b", strings.Repeat("a", 129)} {
		t.Setenv("OPEN_GUARDRAIL_INSTANCE_ID", id)
		if err := Serve(t.Context(), config.Config{}, nil); err == nil || !strings.Contains(err.Error(), "OPEN_GUARDRAIL_INSTANCE_ID") {
			t.Fatalf("instance ID %q: %v", id, err)
		}
	}
}
