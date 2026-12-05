// Package usecase holds the application use-cases: the orchestration of
// domain services and adapters into a complete workflow. The pipeline use-case
// fetches raw proxies from the configured sources and validates them through
// the network checker, without knowing where either comes from.
package usecase

import (
	"context"
	"errors"
	"fmt"
	"proxy-checker/internal/common"
	"proxy-checker/internal/config"
	"proxy-checker/internal/fetcher"
	"proxy-checker/internal/services"
)

//go:generate mockgen -destination=../mocks/mock_usecase.go -package=mocks proxy-checker/internal/usecase PipelineRunner,ListCache

type (
	// SourceFetchStat reports how many raw proxy items a single source provided.
	SourceFetchStat struct {
		Source common.Source
		Count  int
	}

	// FetchStats aggregates per-source fetch counts and the grand total.
	FetchStats struct {
		// PerSource holds one entry per fetcher, in pipeline fetcher order.
		PerSource []SourceFetchStat
		// Total is the number of items fetched across all sources.
		Total int
	}

	// PipelineCallbacks are invoked at the fetch and validation boundaries
	// so callers can report progress without knowing the pipeline internals.
	PipelineCallbacks struct {
		OnFetched  func(stats FetchStats)
		OnProgress func(current, total int)
	}

	// PipelineConfig is the narrow projection of the application configuration
	// relevant to the pipeline. It decouples the pipeline from the full config.
	PipelineConfig struct {
		// CheckParams carries the network-validation settings (promoted fields).
		services.CheckParams

		RTT   int
		Pages int
		Lang  string
	}

	// PipelineParams groups all required dependencies and configuration for running the pipeline.
	PipelineParams struct {
		Fetchers []SourceFetcher
		Verifier services.ProxyVerifier
		// Checker is the network validation service. The default runner injects
		// it from its constructor when unset; tests can supply their own mock.
		Checker  services.ProxyChecker
		Config   *PipelineConfig
		Resolver common.GeoIPResolver
		// ListCache is an optional cache of raw source lists; nil disables list caching.
		ListCache ListCache
	}

	// ListCache caches raw proxy lists between pipeline runs. Implementations log
	// their operational failures themselves; a returned error only steers the
	// fetch fallback and must never break the scan.
	ListCache interface {
		// Load returns the cached raw items; ErrListCacheMiss signals a stale or absent entry.
		Load(source common.Source, proxyType common.ProxyType) ([]*fetcher.ProxyItem, error)
		Save(source common.Source, proxyType common.ProxyType, items []*fetcher.ProxyItem) error
	}

	// defaultPipelineRunner is the concrete implementation of PipelineRunner.
	defaultPipelineRunner struct {
		checker services.ProxyChecker
	}

	// PipelineRunner defines an interface for executing the proxy fetching and checking pipeline.
	// This allows decoupling GUI/CLI from the concrete implementation for testability.
	PipelineRunner interface {
		Run(ctx context.Context, params PipelineParams, cb PipelineCallbacks) ([]*services.ProxyItemFull, error)
	}

	// SourceFetcher binds a ProxySource implementation with its corresponding Source identifier.
	SourceFetcher struct {
		Source  common.Source
		Fetcher ProxySource
	}

	// ProxySource defines the port for retrieving raw proxy items from an
	// external source. It is implemented by fetcher adapters.
	ProxySource interface {
		Fetch(ctx context.Context, settings fetcher.Settings) ([]*fetcher.ProxyItem, error)
	}
)

// ErrListCacheMiss signals that a raw list is absent or expired in the cache.
// It is returned by ListCache implementations and consumed by the pipeline.
var ErrListCacheMiss = errors.New("list cache miss")

// NewPipelineConfig projects the application configuration onto the narrow pipeline DTO.
func NewPipelineConfig(cfg *config.Config) *PipelineConfig {
	return &PipelineConfig{
		CheckParams: *services.NewCheckParams(cfg),
		RTT:         cfg.RTT,
		Pages:       cfg.Pages,
		Lang:        cfg.Lang,
	}
}

// NewDefaultPipelineRunner creates a standard PipelineRunner bound to the
// given network checker (assembled in the composition root).
func NewDefaultPipelineRunner(checker services.ProxyChecker) PipelineRunner {
	return &defaultPipelineRunner{checker: checker}
}

// Run injects the bound checker into the params when the caller did not
// supply one, then executes the pipeline.
func (r *defaultPipelineRunner) Run(
	ctx context.Context,
	params PipelineParams,
	cb PipelineCallbacks,
) ([]*services.ProxyItemFull, error) {
	if params.Checker == nil {
		params.Checker = r.checker
	}
	return RunPipeline(ctx, params, cb)
}

// RunPipeline fetches proxies from all configured sources and validates them concurrently.
// A fetcher failure terminates the pipeline; per-proxy check failures only filter the item out.
func RunPipeline(ctx context.Context, params PipelineParams, cb PipelineCallbacks) ([]*services.ProxyItemFull, error) {
	if len(params.Fetchers) == 0 {
		return nil, errors.New("pipeline initialization error: fetchers list is empty")
	}
	if params.Verifier == nil {
		return nil, errors.New("pipeline initialization error: verifier is nil")
	}
	if params.Checker == nil {
		return nil, errors.New("pipeline initialization error: checker is nil")
	}
	if params.Config == nil {
		return nil, errors.New("pipeline initialization error: config is nil")
	}

	settings := fetcher.Settings{
		Type:     params.Config.Type,
		MaxRTT:   params.Config.RTT,
		Pages:    params.Config.Pages,
		Timeout:  int(params.Config.Timeout),
		Resolver: params.Resolver,
		Lang:     params.Config.Lang,
	}

	fetchStats, allProxies, fetchErr := fetchAllSources(ctx, params, settings)
	if fetchErr != nil {
		return nil, fetchErr
	}

	if cb.OnFetched != nil {
		cb.OnFetched(fetchStats)
	}

	validProxies := params.Checker.CheckBatch(
		ctx,
		allProxies,
		&params.Config.CheckParams,
		params.Verifier,
		cb.OnProgress,
	)

	return validProxies, nil
}

// fetchAllSources runs the fetch phase over every configured source: each
// source goes through the list cache with a regular fetch as the fallback.
// Per-source statistics report raw counts; Total reports the number of unique
// proxies handed to the checker after deduplication by host and port.
func fetchAllSources(
	ctx context.Context,
	params PipelineParams,
	settings fetcher.Settings,
) (FetchStats, []*fetcher.ProxyItem, error) {
	fetchStats := FetchStats{
		PerSource: make([]SourceFetchStat, 0, len(params.Fetchers)),
	}
	var allProxies []*fetcher.ProxyItem
	for _, sourceFetcher := range params.Fetchers {
		items, err := loadCachedOrFetch(ctx, sourceFetcher, settings, params.ListCache)
		if err != nil {
			return FetchStats{}, nil, fmt.Errorf("pipeline fetch error: %w", err)
		}
		for _, item := range items {
			item.Source = sourceFetcher.Source
		}
		fetchStats.PerSource = append(fetchStats.PerSource, SourceFetchStat{Source: sourceFetcher.Source, Count: len(items)})
		allProxies = append(allProxies, items...)
	}
	allProxies = dedupProxyItems(allProxies)
	fetchStats.Total = len(allProxies)
	return fetchStats, allProxies, nil
}

// dedupProxyItems drops items that share a host and port, keeping the first
// occurrence in source order. The first source that provided a proxy therefore
// stays in its Source field and is what the results table displays.
func dedupProxyItems(items []*fetcher.ProxyItem) []*fetcher.ProxyItem {
	seen := make(map[string]struct{}, len(items))
	unique := make([]*fetcher.ProxyItem, 0, len(items))
	for _, item := range items {
		key := item.Host + ":" + item.Port
		if _, exists := seen[key]; exists {
			continue
		}
		seen[key] = struct{}{}
		unique = append(unique, item)
	}
	return unique
}

// loadCachedOrFetch returns raw proxy items from the list cache when it is fresh,
// falling back to the regular fetch and refreshing the cache afterwards.
// An empty cached list is treated as a miss, and an empty fetch result is not
// cached: a source serving a stub page (e.g. ISP/RKN block page) would otherwise
// pin zero proxies for the whole cache TTL.
func loadCachedOrFetch(
	ctx context.Context,
	sourceFetcher SourceFetcher,
	settings fetcher.Settings,
	listCache ListCache,
) ([]*fetcher.ProxyItem, error) {
	if listCache != nil {
		// Any cache failure (miss or read error) simply falls back to the regular fetch.
		if cached, loadErr := listCache.Load(sourceFetcher.Source, settings.Type); loadErr == nil && len(cached) > 0 {
			return cached, nil
		}
	}

	items, err := sourceFetcher.Fetcher.Fetch(ctx, settings)
	if err != nil {
		return nil, err
	}

	if listCache != nil && len(items) > 0 {
		// Write failures are logged by the adapter; they only cost the next run a re-fetch.
		_ = listCache.Save(sourceFetcher.Source, settings.Type, items)
	}

	return items, nil
}
