package webcli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/goccy/go-yaml"
	"github.com/sandrolain/sdt/internal/websearch"
	"github.com/spf13/cobra"
)

type searchOutput struct {
	SchemaVersion int                  `json:"schema_version" yaml:"schema_version"`
	Query         string               `json:"query" yaml:"query"`
	Results       []searchResultOutput `json:"results" yaml:"results"`
	Attempts      []websearch.Attempt  `json:"attempts" yaml:"attempts"`
}

type searchResultOutput struct {
	URL          string `json:"url" yaml:"url"`
	CanonicalURL string `json:"canonical_url" yaml:"canonical_url"`
	Title        string `json:"title" yaml:"title"`
	Snippet      string `json:"snippet" yaml:"snippet"`
}

var makeProviderSet = websearch.NewProviderSet

func newSearchCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "search <query>",
		Short: "Search with the explicitly configured provider order",
		RunE: func(cmd *cobra.Command, args []string) error {
			return runSearch(cmd, args[0])
		},
	}
	cmd.Flags().StringSlice("provider", nil, "Ordered provider list; overrides config and SDTWEB_PROVIDERS")
	cmd.Flags().String("endpoint", "", "Endpoint override for the first configured provider")
	cmd.Flags().Int("limit", 0, "Maximum results (default 10)")
	cmd.Flags().Int("timeout", 0, "Request deadline in seconds (default 30)")
	cmd.Flags().String("language", "", "Search language")
	cmd.Flags().StringSlice("category", nil, "Search category; repeatable")
	cmd.Flags().StringSlice("engine", nil, "Search engine; repeatable")
	cmd.Flags().String("time-range", "", "Time filter: day|month|year")
	return cmd
}

func runSearch(cmd *cobra.Command, query string) error {
	format, err := outputFormat(cmd)
	if err != nil {
		return err
	}
	path, err := configPath(cmd)
	if err != nil {
		return err
	}
	cfg, err := loadConfig(path)
	if err != nil {
		return err
	}
	names, err := resolveProviderNames(cmd)
	if err != nil {
		return err
	}
	endpoint, err := cmd.Flags().GetString("endpoint")
	if err != nil {
		return err
	}
	if !cmd.Flags().Changed("endpoint") && os.Getenv("SDTWEB_ENDPOINT") != "" {
		endpoint = os.Getenv("SDTWEB_ENDPOINT")
	}
	if err := validateEndpoint(endpoint); err != nil {
		return fmt.Errorf("endpoint: %w", err)
	}
	providers, err := cfg.providerConfigs(names, endpoint)
	if err != nil {
		return err
	}
	set, _, err := makeProviderSet(providers, os.Getenv)
	if err != nil {
		return err
	}
	limit, err := resolvedInt(cmd, "limit", "SDTWEB_RESULT_LIMIT", cfg.ResultLimit, 10)
	if err != nil {
		return err
	}
	if limit <= 0 {
		return fmt.Errorf("result limit must be positive")
	}
	categories, err := resolvedSlice(cmd, "category", "SDTWEB_CATEGORIES", cfg.Categories)
	if err != nil {
		return err
	}
	engines, err := resolvedSlice(cmd, "engine", "SDTWEB_ENGINES", cfg.Engines)
	if err != nil {
		return err
	}
	language, err := resolvedString(cmd, "language", "SDTWEB_LANGUAGE", cfg.Language)
	if err != nil {
		return err
	}
	timeRange, err := resolvedString(cmd, "time-range", "SDTWEB_TIME_RANGE", cfg.TimeRange)
	if err != nil {
		return err
	}
	options := websearch.QueryOptions{Language: language, Categories: categories, Engines: engines, TimeRange: timeRange}
	if err := options.Validate(); err != nil {
		return err
	}
	timeout, err := resolvedInt(cmd, "timeout", "SDTWEB_TIMEOUT_SECONDS", cfg.TimeoutSeconds, 30)
	if err != nil {
		return err
	}
	if timeout <= 0 {
		return fmt.Errorf("timeout must be positive")
	}
	ctx, cancel := context.WithTimeout(cmd.Context(), time.Duration(timeout)*time.Second)
	defer cancel()
	commandProgress(cmd).Progress("search", 0, 1)
	results, attempts, err := set.SearchWithOptions(ctx, query, limit, options)
	if err != nil {
		return errors.New("search failed; check the configured providers, credentials and network access")
	}
	for i := range attempts {
		if attempts[i].Error != "" {
			attempts[i].Error = "provider request failed"
		}
	}
	payload := searchOutput{SchemaVersion: schemaVersion, Query: query, Results: make([]searchResultOutput, 0, len(results)), Attempts: attempts}
	for _, result := range results {
		payload.Results = append(payload.Results, searchResultOutput{URL: result.URL, CanonicalURL: result.CanonicalURL, Title: result.Title, Snippet: result.Snippet})
	}
	return writeSearchOutput(cmd, format, payload)
}

func resolvedString(cmd *cobra.Command, flag, env, configured string) (string, error) {
	if cmd.Flags().Changed(flag) {
		return cmd.Flags().GetString(flag)
	}
	if value := strings.TrimSpace(os.Getenv(env)); value != "" {
		return value, nil
	}
	return configured, nil
}

func resolvedSlice(cmd *cobra.Command, flag, env string, configured []string) ([]string, error) {
	if cmd.Flags().Changed(flag) {
		return cmd.Flags().GetStringSlice(flag)
	}
	if value := strings.TrimSpace(os.Getenv(env)); value != "" {
		var values []string
		for _, item := range strings.Split(value, ",") {
			if strings.TrimSpace(item) != "" {
				values = append(values, strings.TrimSpace(item))
			}
		}
		return values, nil
	}
	return configured, nil
}

func resolveProviderNames(cmd *cobra.Command) ([]string, error) {
	if cmd.Flags().Changed("provider") {
		return cmd.Flags().GetStringSlice("provider")
	}
	if raw := strings.TrimSpace(os.Getenv("SDTWEB_PROVIDERS")); raw != "" {
		var names []string
		for _, name := range strings.Split(raw, ",") {
			if strings.TrimSpace(name) != "" {
				names = append(names, strings.TrimSpace(name))
			}
		}
		return names, nil
	}
	return nil, nil
}

func resolvedInt(cmd *cobra.Command, flag, env string, configured, fallback int) (int, error) {
	if cmd.Flags().Changed(flag) {
		return cmd.Flags().GetInt(flag)
	}
	if raw := strings.TrimSpace(os.Getenv(env)); raw != "" {
		value, err := strconv.Atoi(raw)
		if err != nil {
			return 0, fmt.Errorf("%s must be an integer", env)
		}
		return value, nil
	}
	if configured != 0 {
		return configured, nil
	}
	return fallback, nil
}

func writeSearchOutput(cmd *cobra.Command, format string, payload searchOutput) error {
	switch format {
	case formatJSON:
		enc := json.NewEncoder(cmd.OutOrStdout())
		enc.SetIndent("", "  ")
		return enc.Encode(payload)
	case "yaml":
		data, err := yaml.Marshal(payload)
		if err == nil {
			_, err = cmd.OutOrStdout().Write(data)
		}
		return err
	default:
		if len(payload.Results) == 0 {
			_, err := fmt.Fprintln(cmd.OutOrStdout(), "No results.")
			return err
		}
		for i, result := range payload.Results {
			if _, err := fmt.Fprintf(cmd.OutOrStdout(), "%d. %s\n   %s\n", i+1, result.Title, result.URL); err != nil {
				return err
			}
			if result.Snippet != "" {
				if _, err := fmt.Fprintf(cmd.OutOrStdout(), "   %s\n", result.Snippet); err != nil {
					return err
				}
			}
		}
		return nil
	}
}
