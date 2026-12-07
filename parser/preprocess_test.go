package parser

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/ghodss/yaml"
)

func loadPreprocessSpec(t *testing.T, src string) *openapi3.T {
	t.Helper()
	spec, err := openapi3.NewLoader().LoadFromData([]byte(src))
	if err != nil {
		t.Fatalf("load spec: %v", err)
	}
	return spec
}

func preprocessedSpec(t *testing.T, src string) *openapi3.T {
	t.Helper()
	spec := loadPreprocessSpec(t, src)
	if _, err := PreprocessInlineSchemas(spec); err != nil {
		t.Fatalf("PreprocessInlineSchemas: %v", err)
	}
	return spec
}

func componentSchemas(spec *openapi3.T) openapi3.Schemas {
	if spec.Components == nil {
		return nil
	}
	return spec.Components.Schemas
}

func componentNames(spec *openapi3.T) []string {
	names := make([]string, 0, len(componentSchemas(spec)))
	for name := range componentSchemas(spec) {
		names = append(names, name)
	}
	return names
}

func requireComponent(t *testing.T, spec *openapi3.T, name string) *openapi3.SchemaRef {
	t.Helper()
	ref, ok := componentSchemas(spec)[name]
	if !ok {
		t.Fatalf("component %q not found; have %v", name, componentNames(spec))
	}
	if ref == nil || ref.Value == nil {
		t.Fatalf("component %q has a nil value", name)
	}
	if ref.Ref != "" {
		t.Fatalf("component %q must not be a $ref, got %q", name, ref.Ref)
	}
	return ref
}

func requireNoComponent(t *testing.T, spec *openapi3.T, name string) {
	t.Helper()
	if _, ok := componentSchemas(spec)[name]; ok {
		t.Fatalf("component %q should not exist; have %v", name, componentNames(spec))
	}
}

func operationAt(t *testing.T, spec *openapi3.T, path, method string) *openapi3.Operation {
	t.Helper()
	pathItem := spec.Paths.Map()[path]
	if pathItem == nil {
		t.Fatalf("path %q not found", path)
	}
	op := pathItem.Operations()[strings.ToUpper(method)]
	if op == nil {
		t.Fatalf("operation %s %s not found", method, path)
	}
	return op
}

func TestPreprocessInlineRequestBody(t *testing.T) {
	spec := preprocessedSpec(t, `
openapi: 3.0.3
info:
  title: test
  version: "1.0"
paths:
  /users:
    post:
      operationId: createUser
      requestBody:
        content:
          application/json:
            schema:
              type: object
              properties:
                name:
                  type: string
                address:
                  type: object
                  properties:
                    street:
                      type: string
`)

	address := requireComponent(t, spec, "CreateUserRequestBodyAddress")
	if _, ok := address.Value.Properties["street"]; !ok {
		t.Fatalf("address component lost its street property")
	}
	body := requireComponent(t, spec, "CreateUserRequestBody")

	addrRef, ok := body.Value.Properties["address"]
	if !ok || addrRef == nil {
		t.Fatalf("body component lost its address property")
	}
	if addrRef.Ref != "#/components/schemas/CreateUserRequestBodyAddress" {
		t.Fatalf("address property ref = %q", addrRef.Ref)
	}

	nameRef := body.Value.Properties["name"]
	if nameRef == nil || nameRef.Ref != "" {
		t.Fatalf("scalar property name should stay inline, got %#v", nameRef)
	}

	op := operationAt(t, spec, "/users", "post")
	mt := op.RequestBody.Value.Content["application/json"]
	if mt.Schema.Ref != "#/components/schemas/CreateUserRequestBody" {
		t.Fatalf("endpoint schema ref = %q", mt.Schema.Ref)
	}
	if mt.Schema.Value == nil {
		t.Fatalf("endpoint schema value must stay set for validation")
	}
}

func TestPreprocessInlineParameter(t *testing.T) {
	spec := preprocessedSpec(t, `
openapi: 3.0.3
info:
  title: test
  version: "1.0"
paths:
  /users:
    get:
      operationId: listUsers
      parameters:
        - name: filter
          in: query
          schema:
            type: object
            properties:
              status:
                type: string
`)

	requireComponent(t, spec, "ListUsersFilterParameter")
	op := operationAt(t, spec, "/users", "get")
	if got := op.Parameters[0].Value.Schema.Ref; got != "#/components/schemas/ListUsersFilterParameter" {
		t.Fatalf("parameter schema ref = %q", got)
	}
}

func TestPreprocessNamedRequestBodyComponent(t *testing.T) {
	spec := preprocessedSpec(t, `
openapi: 3.0.3
info:
  title: test
  version: "1.0"
components:
  requestBodies:
    UserBody:
      content:
        application/json:
          schema:
            type: object
            properties:
              name:
                type: string
paths:
  /users:
    post:
      operationId: createUser
      requestBody:
        $ref: "#/components/requestBodies/UserBody"
`)

	requireComponent(t, spec, "UserBody")
	if got := len(componentSchemas(spec)); got != 1 {
		t.Fatalf("expected exactly one generated schema, got %d (%v)", got, componentNames(spec))
	}

	op := operationAt(t, spec, "/users", "post")
	if op.RequestBody.Ref != "#/components/requestBodies/UserBody" {
		t.Fatalf("operation request body ref was changed to %q", op.RequestBody.Ref)
	}
}

func TestPreprocessNamedParameterAndHeaderComponents(t *testing.T) {
	spec := preprocessedSpec(t, `
openapi: 3.0.3
info:
  title: test
  version: "1.0"
components:
  parameters:
    FilterParam:
      name: filter
      in: query
      schema:
        type: object
        properties:
          status:
            type: string
  headers:
    X-Trace:
      schema:
        type: object
        properties:
          id:
            type: string
paths: {}
`)

	requireComponent(t, spec, "FilterParam")
	requireComponent(t, spec, "XTrace")
}

func TestPreprocessNestedArrayOfObjects(t *testing.T) {
	spec := preprocessedSpec(t, `
openapi: 3.0.3
info:
  title: test
  version: "1.0"
paths:
  /users:
    post:
      operationId: createUser
      requestBody:
        content:
          application/json:
            schema:
              type: object
              properties:
                tags:
                  type: array
                  items:
                    type: object
                    properties:
                      name:
                        type: string
`)

	requireComponent(t, spec, "CreateUserRequestBodyTagsItem")
	requireNoComponent(t, spec, "CreateUserRequestBodyTags")

	body := requireComponent(t, spec, "CreateUserRequestBody")
	tags := body.Value.Properties["tags"]
	if tags == nil || tags.Value == nil {
		t.Fatalf("tags property is missing")
	}
	if tags.Value.Items.Ref != "#/components/schemas/CreateUserRequestBodyTagsItem" {
		t.Fatalf("tags item ref = %q", tags.Value.Items.Ref)
	}
}

func TestPreprocessNestedMapValueObject(t *testing.T) {
	spec := preprocessedSpec(t, `
openapi: 3.0.3
info:
  title: test
  version: "1.0"
paths:
  /users:
    post:
      operationId: createUser
      requestBody:
        content:
          application/json:
            schema:
              type: object
              properties:
                metadata:
                  type: object
                  additionalProperties:
                    type: object
                    properties:
                      x:
                        type: string
`)

	requireComponent(t, spec, "CreateUserRequestBodyMetadataValue")
	requireNoComponent(t, spec, "CreateUserRequestBodyMetadata")

	body := requireComponent(t, spec, "CreateUserRequestBody")
	metadata := body.Value.Properties["metadata"]
	if metadata == nil || metadata.Value == nil {
		t.Fatalf("metadata property is missing")
	}
	if metadata.Value.AdditionalProperties.Schema.Ref != "#/components/schemas/CreateUserRequestBodyMetadataValue" {
		t.Fatalf("metadata value ref = %q", metadata.Value.AdditionalProperties.Schema.Ref)
	}
}

func TestPreprocessCompositionVariants(t *testing.T) {
	for _, kind := range []string{"allOf", "anyOf", "oneOf"} {
		t.Run(kind, func(t *testing.T) {
			src := `
openapi: 3.0.3
info:
  title: test
  version: "1.0"
components:
  schemas:
    Other:
      type: object
      properties:
        id:
          type: string
paths:
  /users:
    post:
      operationId: createUser
      requestBody:
        content:
          application/json:
            schema:
              ` + kind + `:
                - type: object
                  properties:
                    a:
                      type: string
                - $ref: "#/components/schemas/Other"
`
			spec := preprocessedSpec(t, src)

			requireComponent(t, spec, "CreateUserRequestBodyPart0")
			requireComponent(t, spec, "CreateUserRequestBody")
			requireNoComponent(t, spec, "CreateUserRequestBodyPart1")

			op := operationAt(t, spec, "/users", "post")
			got := op.RequestBody.Value.Content["application/json"].Schema.Ref
			if got != "#/components/schemas/CreateUserRequestBody" {
				t.Fatalf("endpoint schema ref = %q", got)
			}
		})
	}
}

func TestPreprocessExistingRefUntouched(t *testing.T) {
	spec := preprocessedSpec(t, `
openapi: 3.0.3
info:
  title: test
  version: "1.0"
components:
  schemas:
    Existing:
      type: object
      properties:
        id:
          type: string
paths:
  /users:
    post:
      operationId: createUser
      requestBody:
        content:
          application/json:
            schema:
              $ref: "#/components/schemas/Existing"
`)

	if got := len(componentSchemas(spec)); got != 1 {
		t.Fatalf("expected no new components, got %d (%v)", got, componentNames(spec))
	}
	op := operationAt(t, spec, "/users", "post")
	if got := op.RequestBody.Value.Content["application/json"].Schema.Ref; got != "#/components/schemas/Existing" {
		t.Fatalf("existing ref changed to %q", got)
	}
}

func TestPreprocessScalarUntouched(t *testing.T) {
	spec := preprocessedSpec(t, `
openapi: 3.0.3
info:
  title: test
  version: "1.0"
paths:
  /users:
    post:
      operationId: createUser
      requestBody:
        content:
          application/json:
            schema:
              type: string
              format: uuid
`)

	if got := len(componentSchemas(spec)); got != 0 {
		t.Fatalf("expected no components, got %v", componentNames(spec))
	}
	op := operationAt(t, spec, "/users", "post")
	if got := op.RequestBody.Value.Content["application/json"].Schema.Ref; got != "" {
		t.Fatalf("scalar schema was replaced by ref %q", got)
	}
}

func TestPreprocessTopLevelArray(t *testing.T) {
	spec := preprocessedSpec(t, `
openapi: 3.0.3
info:
  title: test
  version: "1.0"
paths:
  /users:
    post:
      operationId: createUser
      requestBody:
        content:
          application/json:
            schema:
              type: array
              items:
                type: object
                properties:
                  name:
                    type: string
`)

	requireComponent(t, spec, "CreateUserRequestBodyItem")
	body := requireComponent(t, spec, "CreateUserRequestBody")
	if body.Value.Items.Ref != "#/components/schemas/CreateUserRequestBodyItem" {
		t.Fatalf("array item ref = %q", body.Value.Items.Ref)
	}

	op := operationAt(t, spec, "/users", "post")
	if got := op.RequestBody.Value.Content["application/json"].Schema.Ref; got != "#/components/schemas/CreateUserRequestBody" {
		t.Fatalf("endpoint schema ref = %q", got)
	}
}

func TestPreprocessResponsesUntouched(t *testing.T) {
	spec := loadPreprocessSpec(t, `
openapi: 3.0.3
info:
  title: test
  version: "1.0"
components:
  responses:
    Error:
      description: error
      content:
        application/json:
          schema:
            type: object
            properties:
              message:
                type: string
paths:
  /users:
    get:
      operationId: listUsers
      responses:
        "200":
          description: ok
          content:
            application/json:
              schema:
                type: object
                properties:
                  id:
                    type: string
`)

	if _, err := PreprocessInlineSchemas(spec); err != nil {
		t.Fatalf("PreprocessInlineSchemas: %v", err)
	}
	if got := len(componentSchemas(spec)); got != 0 {
		t.Fatalf("response schemas must not be extracted, got %v", componentNames(spec))
	}
}

func TestPreprocessPathLevelParametersUntouched(t *testing.T) {
	spec := preprocessedSpec(t, `
openapi: 3.0.3
info:
  title: test
  version: "1.0"
paths:
  /users:
    parameters:
      - name: q
        in: query
        schema:
          type: object
          properties:
            x:
              type: string
    get:
      operationId: listUsers
`)

	if got := len(componentSchemas(spec)); got != 0 {
		t.Fatalf("path-level parameters must not be extracted, got %v", componentNames(spec))
	}
}

func TestPreprocessCollisionWithExistingComponent(t *testing.T) {
	spec := loadPreprocessSpec(t, `
openapi: 3.0.3
info:
  title: test
  version: "1.0"
components:
  schemas:
    CreateUserRequestBody:
      type: object
paths:
  /users:
    post:
      operationId: createUser
      requestBody:
        content:
          application/json:
            schema:
              type: object
              properties:
                name:
                  type: string
`)

	if _, err := PreprocessInlineSchemas(spec); !errors.Is(err, ErrNameCollision) {
		t.Fatalf("expected ErrNameCollision, got %v", err)
	}
}

func TestPreprocessCollisionBetweenGeneratedNames(t *testing.T) {
	spec := loadPreprocessSpec(t, `
openapi: 3.0.3
info:
  title: test
  version: "1.0"
paths:
  /users:
    post:
      operationId: createUser
      requestBody:
        content:
          application/json:
            schema:
              type: object
              properties:
                a:
                  type: string
          application/xml:
            schema:
              type: object
              properties:
                b:
                  type: string
`)

	if _, err := PreprocessInlineSchemas(spec); !errors.Is(err, ErrNameCollision) {
		t.Fatalf("expected ErrNameCollision, got %v", err)
	}
}

func TestPreprocessCaseInsensitiveCollision(t *testing.T) {
	spec := loadPreprocessSpec(t, `
openapi: 3.0.3
info:
  title: test
  version: "1.0"
components:
  schemas:
    createuserrequestbody:
      type: object
paths:
  /users:
    post:
      operationId: createUser
      requestBody:
        content:
          application/json:
            schema:
              type: object
              properties:
                name:
                  type: string
`)

	if _, err := PreprocessInlineSchemas(spec); !errors.Is(err, ErrNameCollision) {
		t.Fatalf("expected ErrNameCollision, got %v", err)
	}
}

func TestPreprocessIsIdempotent(t *testing.T) {
	spec := loadPreprocessSpec(t, `
openapi: 3.0.3
info:
  title: test
  version: "1.0"
paths:
  /users:
    post:
      operationId: createUser
      requestBody:
        content:
          application/json:
            schema:
              type: object
              properties:
                address:
                  type: object
                  properties:
                    street:
                      type: string
`)

	first, err := PreprocessInlineSchemas(spec)
	if err != nil {
		t.Fatalf("first run: %v", err)
	}
	if first == 0 {
		t.Fatalf("first run extracted no schemas")
	}
	afterFirst := len(componentSchemas(spec))

	second, err := PreprocessInlineSchemas(spec)
	if err != nil {
		t.Fatalf("second run: %v", err)
	}
	if second != 0 {
		t.Fatalf("second run extracted %d schemas, want 0", second)
	}
	if got := len(componentSchemas(spec)); got != afterFirst {
		t.Fatalf("second run changed component count from %d to %d", afterFirst, got)
	}
}

func TestPreprocessMarshalRoundTrip(t *testing.T) {
	spec := preprocessedSpec(t, `
openapi: 3.0.3
info:
  title: test
  version: "1.0"
paths:
  /users:
    post:
      operationId: createUser
      requestBody:
        content:
          application/json:
            schema:
              type: object
              properties:
                address:
                  type: object
                  properties:
                    street:
                      type: string
`)

	yamlData, err := yaml.Marshal(spec)
	if err != nil {
		t.Fatalf("yaml marshal: %v", err)
	}
	if _, err := openapi3.NewLoader().LoadFromData(yamlData); err != nil {
		t.Fatalf("re-parse yaml: %v", err)
	}

	jsonData, err := json.MarshalIndent(spec, "", "  ")
	if err != nil {
		t.Fatalf("json marshal: %v", err)
	}
	reloaded, err := openapi3.NewLoader().LoadFromData(jsonData)
	if err != nil {
		t.Fatalf("re-parse json: %v", err)
	}
	if re := reloaded.Components.Schemas["CreateUserRequestBody"]; re == nil || re.Ref != "" {
		t.Fatalf("re-parsed spec lost CreateUserRequestBody component")
	}
}

func TestParseOpenAPISpecFilePreprocessToggle(t *testing.T) {
	src := `
openapi: 3.0.3
info:
  title: test
  version: "1.0"
paths:
  /users:
    post:
      operationId: createUser
      requestBody:
        required: true
        content:
          application/json:
            schema:
              type: object
              properties:
                name:
                  type: string
      responses:
        "200":
          description: ok
`
	path := filepath.Join(t.TempDir(), "spec.yaml")
	if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
		t.Fatalf("write spec: %v", err)
	}

	t.Run("skip", func(t *testing.T) {
		spec, err := ParseOpenAPISpecFile(path, WithSkipPreprocess(true))
		if err != nil {
			t.Fatalf("ParseOpenAPISpecFile: %v", err)
		}
		if got := len(componentSchemas(spec)); got != 0 {
			t.Fatalf("skip-preprocess extracted %v", componentNames(spec))
		}
		op := operationAt(t, spec, "/users", "post")
		if got := op.RequestBody.Value.Content["application/json"].Schema.Ref; got != "" {
			t.Fatalf("skip-preprocess replaced schema with ref %q", got)
		}
	})

	t.Run("default", func(t *testing.T) {
		spec, err := ParseOpenAPISpecFile(path)
		if err != nil {
			t.Fatalf("ParseOpenAPISpecFile: %v", err)
		}
		requireComponent(t, spec, "CreateUserRequestBody")
		op := operationAt(t, spec, "/users", "post")
		if got := op.RequestBody.Value.Content["application/json"].Schema.Ref; got != "#/components/schemas/CreateUserRequestBody" {
			t.Fatalf("endpoint schema ref = %q", got)
		}
	})
}

func TestToPascal(t *testing.T) {
	cases := map[string]string{
		"createUser":     "CreateUser",
		"create_user":    "CreateUser",
		"X-Trace":        "XTrace",
		"/users/{id}":    "UsersId",
		"user.name":      "UserName",
		"123abc":         "Schema123abc",
		"":               "",
		"API_user-id":    "APIUserId",
		"two  spaces":    "TwoSpaces",
		"already_pascal": "AlreadyPascal",
	}
	for in, want := range cases {
		if got := toPascal(in); got != want {
			t.Errorf("toPascal(%q) = %q, want %q", in, got, want)
		}
	}
}
