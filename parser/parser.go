package parser

import (
	fs "dredger/fileUtils"
	"errors"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/rs/zerolog/log"
)

// ParseOption configures ParseOpenAPISpecFile.
type ParseOption func(*parseConfig)

type parseConfig struct {
	skipPreprocess bool
}

// WithSkipPreprocess disables the inline-schema preprocessing pass when true.
func WithSkipPreprocess(skip bool) ParseOption {
	return func(c *parseConfig) { c.skipPreprocess = skip }
}

func ParseOpenAPISpecFile(path string, opts ...ParseOption) (*openapi3.T, error) {
	cfg := parseConfig{}
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}

	if !fs.CheckIfFileExists(path) {
		return nil, errors.New("file not found")
	}

	loader := openapi3.NewLoader()
	loader.IsExternalRefsAllowed = true // TODO make configurable by flag

	// spec, err := loader.LoadFromFile(path)
	spec, err := loadSpec(loader, path, nil)
	if err != nil {
		return nil, err
	}

	log.Info().Msg("OpenAPI Spec file loaded successfully.")

	if !cfg.skipPreprocess {
		n, err := PreprocessInlineSchemas(spec)
		if err != nil {
			return nil, err
		}
		log.Info().Int("schemas", n).Msg("Inline schemas moved to components/schemas")
	}

	err = spec.Validate(loader.Context)
	if err != nil {
		return nil, err
	}

	log.Info().Msg("OpenAPI Spec file validated successfully.")

	return spec, err
}
