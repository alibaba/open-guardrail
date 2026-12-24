package spec

import (
	_ "embed"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"github.com/santhosh-tekuri/jsonschema/v6/kind"
)

//go:embed guardrailspec.schema.json
var documentSchemaJSON string

var documentSchema = compileDocumentSchema()

func compileDocumentSchema() *jsonschema.Schema {
	const location = "urn:open-guardrail:guardrailspec:v1alpha1"
	document, err := jsonschema.UnmarshalJSON(strings.NewReader(documentSchemaJSON))
	if err != nil {
		panic(fmt.Errorf("decode embedded GuardrailSpec schema: %w", err))
	}
	compiler := jsonschema.NewCompiler()
	// All references and the draft meta-schema are embedded. Never load files
	// or remote resources while compiling the document contract.
	compiler.UseLoader(jsonschema.SchemeURLLoader{})
	if err := compiler.AddResource(location, document); err != nil {
		panic(fmt.Errorf("register embedded GuardrailSpec schema: %w", err))
	}
	schema, err := compiler.Compile(location)
	if err != nil {
		panic(fmt.Errorf("compile embedded GuardrailSpec schema: %w", err))
	}
	return schema
}

// JSON Schema owns structure. Go adds Unicode blank checks and uniqueness
// of sibling IDs. Only diagnostics need ordering: schema traversal is unordered.
func validateDocument(value any) error {
	var first diagnostic
	if err := documentSchema.Validate(value); err != nil {
		var validation *jsonschema.ValidationError
		if !errors.As(err, &validation) || !first.schemaError(validation) {
			return invalid("Spec contains unknown fields or incorrect field types")
		}
	}
	first.semantics(value, nil)
	return first.err
}

type diagnostic struct {
	order []int
	err   error
}

func (d *diagnostic) schemaError(e *jsonschema.ValidationError) bool {
	switch issue := e.ErrorKind.(type) {
	case *kind.Type, *kind.AdditionalProperties:
		// Shape errors take precedence over all content errors.
		return false
	case *kind.Required:
		for _, field := range issue.Missing {
			d.consider(append(slices.Clone(e.InstanceLocation), field), true)
		}
	default:
		if len(e.Causes) == 0 {
			_, empty := issue.(*kind.MinItems)
			d.consider(e.InstanceLocation, empty)
		}
	}
	for _, cause := range e.Causes {
		if !d.schemaError(cause) {
			return false
		}
	}
	return true
}

func (d *diagnostic) semantics(value any, path []string) {
	switch v := value.(type) {
	case map[string]any:
		for field, child := range v {
			d.semantics(child, append(path, field))
		}
	case []any:
		ids := map[string]bool{}
		for i, child := range v {
			item := append(path, strconv.Itoa(i))
			if obj, ok := child.(map[string]any); ok {
				if id, ok := obj["id"].(string); ok {
					if ids[id] {
						d.consider(append(item, "id"), false)
					}
					ids[id] = true
				}
			}
			d.semantics(child, item)
		}
	case string:
		if strings.TrimSpace(v) == "" {
			d.consider(path, false)
		}
	}
}

// Required fields are declared in public error order. Array indices sort
// numerically, with an array's own constraints before its elements.
func (d *diagnostic) consider(path []string, missingOrEmpty bool) {
	// An absent spec historically reports its first required field.
	if len(path) == 1 && path[0] == "spec" {
		path = []string{"spec", "description"}
	}
	s := documentSchema
	order := make([]int, 0, len(path))
	for _, part := range path {
		if s.Items2020 != nil {
			index, _ := strconv.Atoi(part)
			order = append(order, index)
			s = s.Items2020
		} else {
			order = append(order, slices.Index(s.Required, part))
			s = s.Properties[part]
		}
		if s.Ref != nil {
			s = s.Ref
		}
	}
	if d.err == nil || slices.Compare(order, d.order) < 0 {
		d.order = order
		d.err = fieldError(path, s, missingOrEmpty)
	}
}

func fieldError(path []string, s *jsonschema.Schema, missingOrEmpty bool) error {
	const identity = "Expected apiVersion guardrail.open/v1alpha1, kind GuardrailSpec and a valid metadata.name"
	if len(path) == 0 || path[0] != "spec" {
		return invalid(identity)
	}
	if s.MaxLength != nil {
		label := strings.Join(path, ".")
		if len(path) >= 6 {
			label = "evidence." + path[5]
		} else if len(path) >= 4 {
			label = "check." + strings.Join(path[3:], ".")
		}
		return invalid(fmt.Sprintf("%s must be non-blank and at most %d characters", label, *s.MaxLength))
	}
	if s.MaxItems != nil && s.MinItems != nil {
		if len(path) == 2 {
			return invalid(fmt.Sprintf("spec.checks must contain %d–%d checks", *s.MinItems, *s.MaxItems))
		}
		i, _ := strconv.Atoi(path[2])
		return invalid(fmt.Sprintf("Check %d needs %d–%d evidence requirements", i+1, *s.MinItems, *s.MaxItems))
	}
	if len(path) >= 4 {
		i, _ := strconv.Atoi(path[2])
		switch path[3] {
		case "id":
			return invalid(fmt.Sprintf("Check %d needs a unique valid id", i+1))
		case "criteria":
			return invalid(fmt.Sprintf("Check %d needs criteria", i+1))
		case "evidenceRequirements":
			if len(path) >= 6 && path[5] == "id" {
				return invalid(fmt.Sprintf("Check %d needs unique valid evidence ids", i+1))
			}
			if missingOrEmpty {
				return invalid("GuardrailSpec evidence requires appliesToVerdicts")
			}
			return invalid("Evidence appliesToVerdicts must contain unique PASS, BLOCKED or UNKNOWN values")
		}
	}
	return invalid("Spec contains unknown fields or incorrect field types")
}
