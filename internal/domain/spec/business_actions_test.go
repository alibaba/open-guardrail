package spec

import (
	"encoding/json"
	"os"
	"testing"
)

func TestBusinessActionExamples(t *testing.T) {
	for _, example := range []struct {
		name     string
		validFor int64
	}{
		{"outbound-comms", 300},
		{"refund-check", 60},
	} {
		t.Run(example.name, func(t *testing.T) {
			raw, err := os.ReadFile("../../../integrations/business_actions/" + example.name + ".yaml")
			if err != nil {
				t.Fatal(err)
			}
			canonical, _, err := Validate(string(raw))
			if err != nil {
				t.Fatal(err)
			}
			var document Document
			if err := json.Unmarshal([]byte(canonical), &document); err != nil {
				t.Fatal(err)
			}
			validFor, err := ResolveValidForSeconds(canonical)
			if err != nil || validFor != example.validFor || document.Metadata.Name != example.name {
				t.Fatalf("invalid example identity or validity: %q %d %v", document.Metadata.Name, validFor, err)
			}
			if len(document.Spec.Checks) != 2 {
				t.Fatal("both business checks are required")
			}
			for _, check := range document.Spec.Checks {
				for _, evidence := range check.EvidenceRequirements {
					if len(evidence.AppliesToVerdicts) != 3 {
						t.Fatal("evidence is required for PASS, BLOCKED and UNKNOWN")
					}
				}
			}
		})
	}
}
