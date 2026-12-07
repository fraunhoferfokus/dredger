package parser

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/getkin/kin-openapi/openapi3"
)

// ErrNameCollision is returned when preprocessing a spec would create a
// component schema name that already exists or was generated earlier in the
// same preprocessing run.
var ErrNameCollision = errors.New("inline schema name collision")

// PreprocessInlineSchemas moves inline complex schemas used by endpoints into
// spec.Components.Schemas and replaces their usage with $refs.
// It returns the number of extracted schemas.
//
// Only operation request bodies and operation parameters, as well as the named
// components.requestBodies, components.parameters and components.headers, are
// processed. Responses, path-level parameters and components.schemas are left
// untouched.
func PreprocessInlineSchemas(spec *openapi3.T) (int, error) {
	if spec == nil {
		return 0, nil
	}

	p := &preprocessor{
		spec:      spec,
		generated: make(map[string]string),
	}
	p.ensureComponents()

	if err := p.processComponents(); err != nil {
		return 0, err
	}
	if err := p.processPaths(); err != nil {
		return 0, err
	}

	return len(p.generated), nil
}

type preprocessor struct {
	spec *openapi3.T
	// generated maps a generated component name to a human-readable source
	// location, used for collision error messages.
	generated map[string]string
}

func (p *preprocessor) ensureComponents() {
	if p.spec.Components == nil {
		p.spec.Components = &openapi3.Components{}
	}
	if p.spec.Components.Schemas == nil {
		p.spec.Components.Schemas = openapi3.Schemas{}
	}
}

// processComponents handles named request bodies, parameters and headers before
// operations, so that operations referencing them can be skipped.
func (p *preprocessor) processComponents() error {
	c := p.spec.Components
	if c == nil {
		return nil
	}

	for _, name := range slices.Sorted(maps.Keys(c.RequestBodies)) {
		rb := c.RequestBodies[name]
		if rb == nil || rb.Ref != "" || rb.Value == nil {
			continue
		}
		location := "components/requestBodies/" + name
		if err := p.extractContent(rb.Value.Content, toPascal(name), location); err != nil {
			return err
		}
	}

	for _, name := range slices.Sorted(maps.Keys(c.Parameters)) {
		param := c.Parameters[name]
		if param == nil || param.Ref != "" || param.Value == nil {
			continue
		}
		location := "components/parameters/" + name
		if err := p.extractParameterValue(param.Value, toPascal(name), location); err != nil {
			return err
		}
	}

	for _, name := range slices.Sorted(maps.Keys(c.Headers)) {
		header := c.Headers[name]
		if header == nil || header.Ref != "" || header.Value == nil {
			continue
		}
		location := "components/headers/" + name
		if err := p.extractParameterValue(&header.Value.Parameter, toPascal(name), location); err != nil {
			return err
		}
	}

	return nil
}

// processPaths handles operation request bodies and parameters.
func (p *preprocessor) processPaths() error {
	if p.spec.Paths == nil {
		return nil
	}

	paths := p.spec.Paths.Map()
	for _, path := range slices.Sorted(maps.Keys(paths)) {
		pathItem := paths[path]
		if pathItem == nil {
			continue
		}

		ops := pathItem.Operations()
		for _, method := range slices.Sorted(maps.Keys(ops)) {
			op := ops[method]
			if op == nil {
				continue
			}

			base := toPascal(op.OperationID)
			if base == "" {
				// Fall back to <Method><PathSegments> when there is no
				// operationId. Keep the method readable (Get instead of GET).
				base = toPascal(strings.ToLower(method)) + toPascal(path)
			}

			if err := p.processOperation(op, base, strings.ToUpper(method), path); err != nil {
				return err
			}
		}
	}

	return nil
}

func (p *preprocessor) processOperation(op *openapi3.Operation, base, method, path string) error {
	if rb := op.RequestBody; rb != nil && rb.Ref == "" && rb.Value != nil {
		location := method + " " + path + " requestBody"
		if err := p.extractContent(rb.Value.Content, base+"RequestBody", location); err != nil {
			return err
		}
	}

	for _, param := range op.Parameters {
		if param == nil || param.Ref != "" || param.Value == nil {
			continue
		}
		location := method + " " + path + " parameter " + param.Value.Name
		name := base + toPascal(param.Value.Name) + "Parameter"
		if err := p.extractParameterValue(param.Value, name, location); err != nil {
			return err
		}
	}

	return nil
}

// extractParameterValue processes both the schema and the content of a
// parameter or header (headers embed Parameter in kin-openapi).
func (p *preprocessor) extractParameterValue(param *openapi3.Parameter, name, location string) error {
	if param.Schema != nil {
		ref, err := p.extract(param.Schema, name, location, true)
		if err != nil {
			return err
		}
		if ref != nil {
			param.Schema = ref
		}
	}
	return p.extractContent(param.Content, name, location)
}

func (p *preprocessor) extractContent(content openapi3.Content, name, location string) error {
	for _, mediaType := range slices.Sorted(maps.Keys(content)) {
		mt := content[mediaType]
		if mt == nil || mt.Schema == nil {
			continue
		}
		ref, err := p.extract(mt.Schema, name, location+" content "+mediaType, true)
		if err != nil {
			return err
		}
		mt.Schema = ref
	}
	return nil
}

// extract recursively processes a schema bottom-up and returns the ref that
// should replace the given usage. Nested changes are applied in place.
func (p *preprocessor) extract(ref *openapi3.SchemaRef, name, location string, topLevel bool) (*openapi3.SchemaRef, error) {
	if ref == nil || ref.Ref != "" || ref.Value == nil {
		return ref, nil
	}
	schema := ref.Value

	// Nested schemas first, so every generated $ref points at an existing
	// component and names stay readable.
	for _, propName := range slices.Sorted(maps.Keys(schema.Properties)) {
		newRef, err := p.extract(
			schema.Properties[propName],
			name+toPascal(propName),
			location+" property "+propName,
			false,
		)
		if err != nil {
			return nil, err
		}
		schema.Properties[propName] = newRef
	}

	if schema.Items != nil {
		newRef, err := p.extract(schema.Items, name+"Item", location+" items", false)
		if err != nil {
			return nil, err
		}
		schema.Items = newRef
	}

	if schema.AdditionalProperties.Schema != nil {
		newRef, err := p.extract(
			schema.AdditionalProperties.Schema,
			name+"Value",
			location+" additionalProperties",
			false,
		)
		if err != nil {
			return nil, err
		}
		schema.AdditionalProperties.Schema = newRef
	}

	compositions := []struct {
		kind string
		refs *openapi3.SchemaRefs
	}{
		{"allOf", &schema.AllOf},
		{"anyOf", &schema.AnyOf},
		{"oneOf", &schema.OneOf},
	}
	for _, comp := range compositions {
		for i := range *comp.refs {
			newRef, err := p.extract(
				(*comp.refs)[i],
				name+"Part"+strconv.Itoa(i),
				location+" "+comp.kind+"["+strconv.Itoa(i)+"]",
				false,
			)
			if err != nil {
				return nil, err
			}
			(*comp.refs)[i] = newRef
		}
	}

	if !needsComponent(schema, topLevel) {
		return ref, nil
	}

	if err := p.insertComponent(name, schema, location); err != nil {
		return nil, err
	}

	return &openapi3.SchemaRef{
		Ref:   "#/components/schemas/" + name,
		Value: schema,
	}, nil
}

// needsComponent reports whether a schema should be moved into
// components/schemas.
func needsComponent(schema *openapi3.Schema, topLevel bool) bool {
	if schema == nil || schema.IsEmpty() || isScalar(schema) {
		return false
	}
	if topLevel {
		return true
	}

	// Nested schemas are named only when they are objects, enums or
	// compositions. Nested arrays and maps are handled by the generator.
	if len(schema.Enum) > 0 ||
		len(schema.AllOf) > 0 || len(schema.AnyOf) > 0 || len(schema.OneOf) > 0 {
		return true
	}
	if len(schema.Properties) > 0 {
		return true
	}
	if schema.Type != nil && schema.Type.Includes("object") && schema.AdditionalProperties.Schema == nil {
		return true
	}

	return false
}

// isScalar reports whether a schema is a plain scalar and should stay inline.
func isScalar(schema *openapi3.Schema) bool {
	if schema == nil {
		return false
	}
	if len(schema.Properties) > 0 || len(schema.Enum) > 0 ||
		len(schema.AllOf) > 0 || len(schema.AnyOf) > 0 || len(schema.OneOf) > 0 {
		return false
	}
	if schema.AdditionalProperties.Schema != nil {
		return false
	}
	if schema.Type == nil {
		return false
	}

	return schema.Type.Includes("string") ||
		schema.Type.Includes("integer") ||
		schema.Type.Includes("number") ||
		schema.Type.Includes("boolean")
}

func (p *preprocessor) insertComponent(name string, value *openapi3.Schema, location string) error {
	schemas := p.spec.Components.Schemas

	if _, exists := schemas[name]; exists {
		if generatedLocation, ok := p.generated[name]; ok {
			return nameCollisionError(name, location, "already generated from: "+generatedLocation)
		}
		return nameCollisionError(name, location, "already exists in: components/schemas")
	}

	for _, existing := range slices.Sorted(maps.Keys(schemas)) {
		if !strings.EqualFold(existing, name) {
			continue
		}
		if generatedLocation, ok := p.generated[existing]; ok {
			return nameCollisionError(name, location, "already generated from: "+generatedLocation)
		}
		return nameCollisionError(name, location,
			fmt.Sprintf("already exists in: components/schemas (case-insensitive match %q)", existing))
	}

	schemas[name] = &openapi3.SchemaRef{Value: value}
	p.generated[name] = location
	return nil
}

func nameCollisionError(name, location, reason string) error {
	return fmt.Errorf("%w: %q\n  generated from: %s\n  %s", ErrNameCollision, name, location, reason)
}

// toPascal converts a string into a deterministic PascalCase identifier.
// Non-letter/non-digit characters act as word boundaries, the first rune of
// each word is uppercased and the rest of the rune case is kept.
func toPascal(s string) string {
	var b strings.Builder
	upperNext := true

	for _, r := range s {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) {
			upperNext = true
			continue
		}
		if upperNext {
			b.WriteRune(unicode.ToUpper(r))
			upperNext = false
			continue
		}
		b.WriteRune(r)
	}

	result := b.String()
	if result == "" {
		return ""
	}
	if first, _ := utf8.DecodeRuneInString(result); unicode.IsDigit(first) {
		return "Schema" + result
	}
	return result
}
