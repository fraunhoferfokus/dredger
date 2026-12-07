package cli

import (
	"encoding/json"
	"fmt"
	"os"

	"dredger/parser"

	"github.com/ghodss/yaml"
	"github.com/rs/zerolog/log"
	"github.com/spf13/cobra"
)

var (
	preprocessOutput string
	preprocessJSON   bool
)

var preprocessCmd = &cobra.Command{
	Use:   "preprocess <path to Spec>",
	Short: "Show the OpenAPI spec after inline-schema preprocessing",
	Long: `Loads an OpenAPI spec, moves inline complex schemas from endpoints into
components/schemas, and prints the result.

The output is a semantic view of what the generator sees. YAML comments,
anchors and the original formatting are lost, and map ordering is normalized.
It is not a formatting-preserving transform.`,
	Args: cobra.ExactArgs(1),
	// Cobra would otherwise print "Error: ..." followed by the full usage
	// block, which buries the actual collision message. Errors are logged via
	// zerolog instead; returning them still yields a non-zero exit code.
	SilenceUsage:  true,
	SilenceErrors: true,
	RunE: func(cmd *cobra.Command, args []string) error {
		if err := runPreprocess(args[0]); err != nil {
			log.Error().Msg(err.Error())
			return err
		}
		return nil
	},
}

func runPreprocess(path string) error {
	spec, err := parser.ParseOpenAPISpecFile(path)
	if err != nil {
		return err
	}

	var data []byte
	if preprocessJSON {
		data, err = json.MarshalIndent(spec, "", "  ")
		if err != nil {
			return err
		}
		data = append(data, '\n')
	} else {
		data, err = yaml.Marshal(spec)
		if err != nil {
			return err
		}
	}

	if preprocessOutput == "" {
		_, err := os.Stdout.Write(data)
		return err
	}
	if err := os.WriteFile(preprocessOutput, data, 0o644); err != nil {
		return fmt.Errorf("writing %s: %w", preprocessOutput, err)
	}
	return nil
}

func init() {
	preprocessCmd.Flags().StringVarP(
		&preprocessOutput,
		"output",
		"o",
		"",
		"write the preprocessed spec to this file instead of stdout",
	)
	preprocessCmd.Flags().BoolVar(&preprocessJSON, "json", false, "emit JSON instead of YAML")
}
