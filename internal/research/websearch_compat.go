package research

import "github.com/sandrolain/sdt/internal/websearch"

// Search types remain aliases for callers migrating to the provider-neutral package.
type SearchResult = websearch.SearchResult
type QueryOptions = websearch.QueryOptions
type SearchUsage = websearch.SearchUsage
type SearchProvider = websearch.SearchProvider
type FirecrawlProvider = websearch.FirecrawlProvider
type ProviderConfig = websearch.ProviderConfig
type ProviderSet = websearch.ProviderSet
type Attempt = websearch.Attempt

const (
	ProviderTavily    = websearch.ProviderTavily
	ProviderFirecrawl = websearch.ProviderFirecrawl
	ProviderExa       = websearch.ProviderExa
	ProviderSearxng   = websearch.ProviderSearxng
)

var ErrMissingAPIKey = websearch.ErrMissingAPIKey
var ErrNoProvider = websearch.ErrNoProvider

func DefaultProviders() []ProviderConfig { return websearch.DefaultProviders() }

func NewProviderSet(cfgs []ProviderConfig, getenv func(string) string) (*ProviderSet, []Attempt, error) {
	return websearch.NewProviderSet(cfgs, getenv)
}

func NewProviderSetFrom(providers ...SearchProvider) *ProviderSet {
	return websearch.NewProviderSetFrom(providers...)
}

func NewFirecrawlProvider(apiKey, apiURL string) (*FirecrawlProvider, error) {
	return websearch.NewFirecrawlProvider(apiKey, apiURL)
}
