package usecase_test

import (
	"context"
	"errors"
	"proxy-checker/internal/common"
	"proxy-checker/internal/config"
	"proxy-checker/internal/fetcher"
	"proxy-checker/internal/mocks"
	"proxy-checker/internal/services"
	"proxy-checker/internal/usecase"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

// basePipelineConfig builds the narrow pipeline config used in pipeline tests.
func basePipelineConfig() *usecase.PipelineConfig {
	return usecase.NewPipelineConfig(&config.Config{
		Type:       common.ProxySOCKS5,
		Sources:    []common.Source{common.SourceProxyMania},
		Timeout:    5 * time.Second,
		Workers:    2,
		DestAddr:   "google.com",
		CheckHTTP2: false,
		Lang:       "en",
	})
}

// expectedFetchSettings computes the exact settings RunPipeline must pass to fetchers.
func expectedFetchSettings(cfg *usecase.PipelineConfig) fetcher.Settings {
	return fetcher.Settings{
		Type:     cfg.Type,
		MaxRTT:   cfg.RTT,
		Pages:    cfg.Pages,
		Timeout:  int(cfg.Timeout),
		Resolver: nil,
		Lang:     cfg.Lang,
	}
}

// fullItem builds a validated pipeline result for the given raw item.
func fullItem(item fetcher.ProxyItem) *services.ProxyItemFull {
	return &services.ProxyItemFull{
		ProxyItem: item,
		CheckResult: services.Result{
			StatusCode: 200,
			ReqLatency: 10 * time.Millisecond,
		},
	}
}

// expectBatch passes the check phase through to the mock checker: the
// orchestration test asserts that RunPipeline delegates the fetched raw items
// to the checker and returns its results unchanged.
func expectBatch(
	ctrl *gomock.Controller,
	rawItems []*fetcher.ProxyItem,
	results []*services.ProxyItemFull,
) *mocks.MockProxyChecker {
	checkerMock := mocks.NewMockProxyChecker(ctrl)
	checkerMock.EXPECT().
		CheckBatch(gomock.Any(), rawItems, gomock.Any(), gomock.Any(), gomock.Any()).
		DoAndReturn(func(
			_ context.Context,
			received []*fetcher.ProxyItem,
			_ *services.CheckParams,
			_ services.ProxyVerifier,
			progress func(current, total int),
		) []*services.ProxyItemFull {
			for current := range received {
				if progress != nil {
					progress(current+1, len(received))
				}
			}
			return results
		})
	return checkerMock
}

// expectBatchEmpty registers a CheckBatch expectation that receives the
// fetched items and returns nothing (all proxies filtered out).
func expectBatchEmpty(ctrl *gomock.Controller) *mocks.MockProxyChecker {
	checkerMock := mocks.NewMockProxyChecker(ctrl)
	checkerMock.EXPECT().
		CheckBatch(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).
		Return(nil)
	return checkerMock
}

// expectBatchPassThrough registers a CheckBatch expectation that converts the
// received raw items (already Source-stamped by the pipeline) into validated
// results, one per item.
func expectBatchPassThrough(ctrl *gomock.Controller) *mocks.MockProxyChecker {
	checkerMock := mocks.NewMockProxyChecker(ctrl)
	checkerMock.EXPECT().
		CheckBatch(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).
		DoAndReturn(func(
			_ context.Context,
			received []*fetcher.ProxyItem,
			_ *services.CheckParams,
			_ services.ProxyVerifier,
			_ func(current, total int),
		) []*services.ProxyItemFull {
			results := make([]*services.ProxyItemFull, 0, len(received))
			for _, raw := range received {
				results = append(results, fullItem(*raw))
			}
			return results
		})
	return checkerMock
}

func TestDefaultPipelineRunner_InjectsChecker(t *testing.T) {
	ctrl := gomock.NewController(t)
	cfg := basePipelineConfig()

	rawItems := []*fetcher.ProxyItem{
		{Host: "8.8.8.8", Port: "8080", Type: common.ProxySOCKS5},
	}
	fetcherMock := mocks.NewMockFetcher(ctrl)
	fetcherMock.EXPECT().
		Fetch(gomock.Any(), expectedFetchSettings(cfg)).
		Return(rawItems, nil)

	// The runner must pass its own checker into RunPipeline, even though
	// the caller leaves PipelineParams.Checker unset.
	checkerMock := mocks.NewMockProxyChecker(ctrl)
	checkerMock.EXPECT().
		CheckBatch(gomock.Any(), rawItems, gomock.Any(), gomock.Any(), gomock.Any()).
		Return([]*services.ProxyItemFull{fullItem(*rawItems[0])})

	runner := usecase.NewDefaultPipelineRunner(checkerMock)
	validProxies, err := runner.Run(t.Context(), usecase.PipelineParams{
		Fetchers: []usecase.SourceFetcher{
			{Source: common.SourceProxyMania, Fetcher: fetcherMock},
		},
		Verifier: mocks.NewMockProxyVerifier(ctrl),
		Config:   cfg,
	}, usecase.PipelineCallbacks{})

	require.NoError(t, err)
	require.Len(t, validProxies, 1)
	assert.Equal(t, "8.8.8.8", validProxies[0].Host)
}

func TestRunPipeline_FetcherReturnsError(t *testing.T) {
	ctrl := gomock.NewController(t)
	cfg := basePipelineConfig()

	fetcherMock := mocks.NewMockFetcher(ctrl)
	fetcherMock.EXPECT().
		Fetch(gomock.Any(), expectedFetchSettings(cfg)).
		Return(nil, errors.New("network error"))

	validProxies, pipelineErr := usecase.RunPipeline(t.Context(), usecase.PipelineParams{
		Fetchers: []usecase.SourceFetcher{
			{Source: common.SourceProxyMania, Fetcher: fetcherMock},
		},
		Checker:  mocks.NewMockProxyChecker(ctrl),
		Verifier: mocks.NewMockProxyVerifier(ctrl),
		Config:   cfg,
	}, usecase.PipelineCallbacks{})

	require.Error(t, pipelineErr)
	assert.Contains(t, pipelineErr.Error(), "pipeline fetch error")
	assert.Nil(t, validProxies)
}

func TestRunPipeline_NilDependencies(t *testing.T) {
	ctrl := gomock.NewController(t)
	cfg := basePipelineConfig()
	ctx := t.Context()

	_, pipelineErr := usecase.RunPipeline(ctx, usecase.PipelineParams{
		Checker:  mocks.NewMockProxyChecker(ctrl),
		Verifier: mocks.NewMockProxyVerifier(ctrl),
		Config:   cfg,
	}, usecase.PipelineCallbacks{})
	require.Error(t, pipelineErr)
	assert.Contains(t, pipelineErr.Error(), "fetchers list is empty")

	_, pipelineErr = usecase.RunPipeline(ctx, usecase.PipelineParams{
		Fetchers: []usecase.SourceFetcher{
			{Source: common.SourceProxyMania, Fetcher: mocks.NewMockFetcher(ctrl)},
		},
		Verifier: nil,
		Config:   cfg,
	}, usecase.PipelineCallbacks{})
	require.Error(t, pipelineErr)
	assert.Contains(t, pipelineErr.Error(), "verifier is nil")

	_, pipelineErr = usecase.RunPipeline(ctx, usecase.PipelineParams{
		Fetchers: []usecase.SourceFetcher{
			{Source: common.SourceProxyMania, Fetcher: mocks.NewMockFetcher(ctrl)},
		},
		Checker:  nil,
		Verifier: mocks.NewMockProxyVerifier(ctrl),
		Config:   cfg,
	}, usecase.PipelineCallbacks{})
	require.Error(t, pipelineErr)
	assert.Contains(t, pipelineErr.Error(), "checker is nil")

	_, pipelineErr = usecase.RunPipeline(ctx, usecase.PipelineParams{
		Fetchers: []usecase.SourceFetcher{
			{Source: common.SourceProxyMania, Fetcher: mocks.NewMockFetcher(ctrl)},
		},
		Checker:  mocks.NewMockProxyChecker(ctrl),
		Verifier: mocks.NewMockProxyVerifier(ctrl),
		Config:   nil,
	}, usecase.PipelineCallbacks{})
	require.Error(t, pipelineErr)
	assert.Contains(t, pipelineErr.Error(), "config is nil")
}

func TestRunPipeline_FetcherReturnsEmptyList(t *testing.T) {
	ctrl := gomock.NewController(t)
	cfg := basePipelineConfig()

	fetcherMock := mocks.NewMockFetcher(ctrl)
	fetcherMock.EXPECT().
		Fetch(gomock.Any(), expectedFetchSettings(cfg)).
		Return([]*fetcher.ProxyItem{}, nil)

	checkerMock := mocks.NewMockProxyChecker(ctrl)
	checkerMock.EXPECT().
		CheckBatch(gomock.Any(), gomock.Len(0), gomock.Any(), gomock.Any(), gomock.Any()).
		Return(nil)

	var fetchedTotal int
	validProxies, pipelineErr := usecase.RunPipeline(t.Context(), usecase.PipelineParams{
		Fetchers: []usecase.SourceFetcher{
			{Source: common.SourceProxyMania, Fetcher: fetcherMock},
		},
		Checker:  checkerMock,
		Verifier: mocks.NewMockProxyVerifier(ctrl),
		Config:   cfg,
	}, usecase.PipelineCallbacks{
		OnFetched: func(fetchStats usecase.FetchStats) { fetchedTotal = fetchStats.Total },
	})

	require.NoError(t, pipelineErr)
	assert.Empty(t, validProxies)
	assert.Equal(t, 0, fetchedTotal)
}

func TestRunPipeline_AllProxiesInvalid(t *testing.T) {
	ctrl := gomock.NewController(t)
	cfg := basePipelineConfig()

	rawItems := []*fetcher.ProxyItem{
		{Host: "1.1.1.1", Port: "8080", Type: common.ProxySOCKS5},
	}
	fetcherMock := mocks.NewMockFetcher(ctrl)
	fetcherMock.EXPECT().
		Fetch(gomock.Any(), expectedFetchSettings(cfg)).
		Return(rawItems, nil)

	// The checker filters out every invalid proxy and returns nothing.
	checkerMock := expectBatchEmpty(ctrl)
	validProxies, pipelineErr := usecase.RunPipeline(t.Context(), usecase.PipelineParams{
		Fetchers: []usecase.SourceFetcher{
			{Source: common.SourceProxyMania, Fetcher: fetcherMock},
		},
		Checker:  checkerMock,
		Verifier: mocks.NewMockProxyVerifier(ctrl),
		Config:   cfg,
	}, usecase.PipelineCallbacks{})

	require.NoError(t, pipelineErr)
	assert.Empty(t, validProxies, "Invalid proxies must be filtered out")
}

func TestRunPipeline_SuccessfulPipeline(t *testing.T) {
	ctrl := gomock.NewController(t)
	cfg := basePipelineConfig()

	rawItems := []*fetcher.ProxyItem{
		{Host: "1.1.1.1", Port: "8080", Type: common.ProxySOCKS5},
		{Host: "2.2.2.2", Port: "8080", Type: common.ProxySOCKS5},
	}
	fetcherMock := mocks.NewMockFetcher(ctrl)
	fetcherMock.EXPECT().
		Fetch(gomock.Any(), expectedFetchSettings(cfg)).
		Return(rawItems, nil)

	checkerMock := expectBatch(ctrl, rawItems, []*services.ProxyItemFull{
		fullItem(*rawItems[1]),
		fullItem(*rawItems[0]),
	})
	verifierMock := mocks.NewMockProxyVerifier(ctrl)
	verifierMock.EXPECT().
		Verify(gomock.Any(), gomock.Any(), gomock.Any()).
		Return(services.Result{ReqLatency: 10 * time.Millisecond, StatusCode: 200}).
		AnyTimes()

	var fetchedTotal int
	var progressCalls []int
	var progressMutex sync.Mutex

	validProxies, pipelineErr := usecase.RunPipeline(t.Context(), usecase.PipelineParams{
		Fetchers: []usecase.SourceFetcher{
			{Source: common.SourceProxyMania, Fetcher: fetcherMock},
		},
		Checker:  checkerMock,
		Verifier: verifierMock,
		Config:   cfg,
	}, usecase.PipelineCallbacks{
		OnFetched: func(fetchStats usecase.FetchStats) { fetchedTotal = fetchStats.Total },
		OnProgress: func(current, _ int) {
			progressMutex.Lock()
			defer progressMutex.Unlock()
			progressCalls = append(progressCalls, current)
		},
	})

	require.NoError(t, pipelineErr)
	require.Len(t, validProxies, 2, "Both valid proxies must be returned")

	assert.Equal(t, 2, fetchedTotal, "OnFetched callback must receive total items count")
	assert.Len(t, progressCalls, 2, "OnProgress must be called for each item")

	// The checker returned the proxies sorted by latency: the use-case must
	// not reorder the validated results.
	assert.Equal(t, "2.2.2.2", validProxies[0].Host)
	assert.Equal(t, "1.1.1.1", validProxies[1].Host)
}

func TestRunPipeline_MultipleFetchersAggregatesResults(t *testing.T) {
	ctrl := gomock.NewController(t)
	cfg := basePipelineConfig()

	proxyManiaItems := []*fetcher.ProxyItem{
		{Host: "1.1.1.1", Port: "8080", Type: common.ProxySOCKS5},
	}
	fetcherMockProxyMania := mocks.NewMockFetcher(ctrl)
	fetcherMockProxyMania.EXPECT().
		Fetch(gomock.Any(), expectedFetchSettings(cfg)).
		Return(proxyManiaItems, nil)

	theSpeedXItems := []*fetcher.ProxyItem{
		{Host: "2.2.2.2", Port: "8080", Type: common.ProxySOCKS5},
	}
	fetcherMockTheSpeedX := mocks.NewMockFetcher(ctrl)
	fetcherMockTheSpeedX.EXPECT().
		Fetch(gomock.Any(), expectedFetchSettings(cfg)).
		Return(theSpeedXItems, nil)

	checkerMock := expectBatch(
		ctrl,
		append(append([]*fetcher.ProxyItem{}, proxyManiaItems...), theSpeedXItems...),
		[]*services.ProxyItemFull{
			fullItem(*proxyManiaItems[0]),
			fullItem(*theSpeedXItems[0]),
		},
	)
	verifierMock := mocks.NewMockProxyVerifier(ctrl)
	verifierMock.EXPECT().
		Verify(gomock.Any(), gomock.Any(), gomock.Any()).
		Return(services.Result{ReqLatency: 10 * time.Millisecond, StatusCode: 200}).
		AnyTimes()

	var fetchedTotal int
	var fetchedStats usecase.FetchStats
	validProxies, pipelineErr := usecase.RunPipeline(t.Context(), usecase.PipelineParams{
		Fetchers: []usecase.SourceFetcher{
			{Source: common.SourceProxyMania, Fetcher: fetcherMockProxyMania},
			{Source: common.SourceTheSpeedX, Fetcher: fetcherMockTheSpeedX},
		},
		Checker:  checkerMock,
		Verifier: verifierMock,
		Config:   cfg,
	}, usecase.PipelineCallbacks{
		OnFetched: func(fetchStats usecase.FetchStats) {
			fetchedStats = fetchStats
			fetchedTotal = fetchStats.Total
		},
	})

	require.NoError(t, pipelineErr)
	assert.Equal(t, 2, fetchedTotal, "OnFetched must receive aggregated count from all fetchers")
	assert.Equal(t, "1.1.1.1", validProxies[0].Host)
	assert.Equal(t, "2.2.2.2", validProxies[1].Host)

	// Per-source breakdown must mirror the fetcher order configured in the pipeline.
	require.Len(t, fetchedStats.PerSource, 2, "OnFetched must carry one entry per fetcher")
	assert.Equal(t, common.SourceProxyMania, fetchedStats.PerSource[0].Source)
	assert.Equal(t, 1, fetchedStats.PerSource[0].Count)
	assert.Equal(t, common.SourceTheSpeedX, fetchedStats.PerSource[1].Source)
	assert.Equal(t, 1, fetchedStats.PerSource[1].Count)
}

func TestRunPipeline_DeduplicatesProxiesAcrossSources(t *testing.T) {
	ctrl := gomock.NewController(t)
	cfg := basePipelineConfig()

	proxyManiaItems := []*fetcher.ProxyItem{
		{Host: "1.1.1.1", Port: "8080", Type: common.ProxySOCKS5},
		{Host: "2.2.2.2", Port: "8080", Type: common.ProxySOCKS5},
	}
	fetcherMockProxyMania := mocks.NewMockFetcher(ctrl)
	fetcherMockProxyMania.EXPECT().
		Fetch(gomock.Any(), expectedFetchSettings(cfg)).
		Return(proxyManiaItems, nil)

	// The first entry repeats a proxy already provided by proxymania. The
	// duplicate must be dropped before the checker sees the batch.
	theSpeedXItems := []*fetcher.ProxyItem{
		{Host: "1.1.1.1", Port: "8080", Type: common.ProxySOCKS5},
		{Host: "3.3.3.3", Port: "1080", Type: common.ProxySOCKS5},
	}
	fetcherMockTheSpeedX := mocks.NewMockFetcher(ctrl)
	fetcherMockTheSpeedX.EXPECT().
		Fetch(gomock.Any(), expectedFetchSettings(cfg)).
		Return(theSpeedXItems, nil)

	checkerMock := expectBatchPassThrough(ctrl)

	var fetchedStats usecase.FetchStats
	validProxies, pipelineErr := usecase.RunPipeline(t.Context(), usecase.PipelineParams{
		Fetchers: []usecase.SourceFetcher{
			{Source: common.SourceProxyMania, Fetcher: fetcherMockProxyMania},
			{Source: common.SourceTheSpeedX, Fetcher: fetcherMockTheSpeedX},
		},
		Checker:  checkerMock,
		Verifier: mocks.NewMockProxyVerifier(ctrl),
		Config:   cfg,
	}, usecase.PipelineCallbacks{
		OnFetched: func(fetchStats usecase.FetchStats) { fetchedStats = fetchStats },
	})

	require.NoError(t, pipelineErr)
	require.Len(t, validProxies, 3, "The duplicate host:port must be checked only once")
	assert.Equal(t, "1.1.1.1", validProxies[0].Host)
	assert.Equal(t, common.SourceProxyMania, validProxies[0].Source, "The first source must remain the displayed source")
	assert.Equal(t, "2.2.2.2", validProxies[1].Host)
	assert.Equal(t, "3.3.3.3", validProxies[2].Host)

	assert.Equal(t, 3, fetchedStats.Total, "Total must count unique proxies, not raw fetches")
	require.Len(t, fetchedStats.PerSource, 2)
	assert.Equal(t, 2, fetchedStats.PerSource[0].Count, "Per-source counts stay raw")
	assert.Equal(t, 2, fetchedStats.PerSource[1].Count, "Per-source counts stay raw")
}

func TestRunPipeline_DeduplicatesCachedItemsAcrossSources(t *testing.T) {
	ctrl := gomock.NewController(t)
	cfg := basePipelineConfig()

	// Both caches return the same address from different source buckets, and
	// neither fetcher may be called while the cached lists are fresh.
	proxyManiaCached := []*fetcher.ProxyItem{
		{Host: "5.5.5.5", Port: "8080", Type: common.ProxySOCKS5},
	}
	theSpeedXCached := []*fetcher.ProxyItem{
		{Host: "5.5.5.5", Port: "8080", Type: common.ProxySOCKS5},
	}
	fetcherMockProxyMania := mocks.NewMockFetcher(ctrl)
	fetcherMockProxyMania.EXPECT().Fetch(gomock.Any(), gomock.Any()).Times(0)
	fetcherMockTheSpeedX := mocks.NewMockFetcher(ctrl)
	fetcherMockTheSpeedX.EXPECT().Fetch(gomock.Any(), gomock.Any()).Times(0)

	listCacheMock := mocks.NewMockListCache(ctrl)
	listCacheMock.EXPECT().
		Load(common.SourceProxyMania, common.ProxySOCKS5).
		Return(proxyManiaCached, nil)
	listCacheMock.EXPECT().
		Load(common.SourceTheSpeedX, common.ProxySOCKS5).
		Return(theSpeedXCached, nil)

	checkerMock := expectBatchPassThrough(ctrl)
	validProxies, pipelineErr := usecase.RunPipeline(t.Context(), usecase.PipelineParams{
		Fetchers: []usecase.SourceFetcher{
			{Source: common.SourceProxyMania, Fetcher: fetcherMockProxyMania},
			{Source: common.SourceTheSpeedX, Fetcher: fetcherMockTheSpeedX},
		},
		Checker:   checkerMock,
		Verifier:  mocks.NewMockProxyVerifier(ctrl),
		Config:    cfg,
		ListCache: listCacheMock,
	}, usecase.PipelineCallbacks{})

	require.NoError(t, pipelineErr)
	require.Len(t, validProxies, 1, "Cached duplicates must be collapsed before validation")
	assert.Equal(t, common.SourceProxyMania, validProxies[0].Source)
}

// runPipelineResult carries both RunPipeline outputs into the test goroutine.
type runPipelineResult struct {
	validProxies []*services.ProxyItemFull
	pipelineErr  error
}

func TestRunPipeline_StopsOnContextCancellation(t *testing.T) {
	ctrl := gomock.NewController(t)
	cfg := basePipelineConfig()

	fetcherMock := mocks.NewMockFetcher(ctrl)
	fetcherMock.EXPECT().
		Fetch(gomock.Any(), gomock.Any()).
		DoAndReturn(func(ctx context.Context, _ fetcher.Settings) ([]*fetcher.ProxyItem, error) {
			// Block until the context is cancelled by the test.
			<-ctx.Done()
			return nil, ctx.Err()
		}).AnyTimes()

	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()

	done := make(chan runPipelineResult, 1)
	go func() {
		validProxies, pipelineErr := usecase.RunPipeline(ctx, usecase.PipelineParams{
			Fetchers: []usecase.SourceFetcher{
				{Source: common.SourceProxyMania, Fetcher: fetcherMock},
			},
			Checker:  mocks.NewMockProxyChecker(ctrl),
			Verifier: mocks.NewMockProxyVerifier(ctrl),
			Config:   cfg,
		}, usecase.PipelineCallbacks{})
		done <- runPipelineResult{validProxies: validProxies, pipelineErr: pipelineErr}
	}()

	select {
	case pipelineResult := <-done:
		require.Error(t, pipelineResult.pipelineErr, "Cancelled pipeline must report the error")
		assert.Contains(t, pipelineResult.pipelineErr.Error(), "pipeline fetch error")
		assert.Nil(t, pipelineResult.validProxies)
	case <-time.After(2 * time.Second):
		t.Fatal("RunPipeline did not exit on context cancellation, potential deadlock")
	}
}

func TestRunPipeline_UsesCachedListWithoutFetch(t *testing.T) {
	ctrl := gomock.NewController(t)
	cfg := basePipelineConfig()

	cachedItems := []*fetcher.ProxyItem{
		{Host: "3.3.3.3", Port: "8080", Type: common.ProxySOCKS5},
	}
	// The fetcher must never be called when the list cache is fresh.
	fetcherMock := mocks.NewMockFetcher(ctrl)
	fetcherMock.EXPECT().Fetch(gomock.Any(), gomock.Any()).Times(0)

	listCacheMock := mocks.NewMockListCache(ctrl)
	listCacheMock.EXPECT().
		Load(common.SourceProxyMania, common.ProxySOCKS5).
		Return(cachedItems, nil)

	checkerMock := expectBatchPassThrough(ctrl)

	validProxies, pipelineErr := usecase.RunPipeline(t.Context(), usecase.PipelineParams{
		Fetchers: []usecase.SourceFetcher{
			{Source: common.SourceProxyMania, Fetcher: fetcherMock},
		},
		Checker:   checkerMock,
		Verifier:  mocks.NewMockProxyVerifier(ctrl),
		Config:    cfg,
		ListCache: listCacheMock,
	}, usecase.PipelineCallbacks{})

	require.NoError(t, pipelineErr)
	require.Len(t, validProxies, 1)
	assert.Equal(t, common.SourceProxyMania, validProxies[0].Source, "Source must be stamped on cached items")
}

func TestRunPipeline_CacheMissFallsBackToFetchAndSaves(t *testing.T) {
	ctrl := gomock.NewController(t)
	cfg := basePipelineConfig()

	fetchedItems := []*fetcher.ProxyItem{
		{Host: "4.4.4.4", Port: "8080", Type: common.ProxySOCKS5},
	}
	fetcherMock := mocks.NewMockFetcher(ctrl)
	fetcherMock.EXPECT().
		Fetch(gomock.Any(), expectedFetchSettings(cfg)).
		Return(fetchedItems, nil)

	listCacheMock := mocks.NewMockListCache(ctrl)
	listCacheMock.EXPECT().
		Load(common.SourceProxyMania, common.ProxySOCKS5).
		Return(nil, usecase.ErrListCacheMiss)
	listCacheMock.EXPECT().
		Save(common.SourceProxyMania, common.ProxySOCKS5, fetchedItems).
		Return(nil)

	verifierMock := mocks.NewMockProxyVerifier(ctrl)

	validProxies, pipelineErr := usecase.RunPipeline(t.Context(), usecase.PipelineParams{
		Fetchers: []usecase.SourceFetcher{
			{Source: common.SourceProxyMania, Fetcher: fetcherMock},
		},
		Checker:   expectBatchPassThrough(ctrl),
		Verifier:  verifierMock,
		Config:    cfg,
		ListCache: listCacheMock,
	}, usecase.PipelineCallbacks{})

	require.NoError(t, pipelineErr)
	require.Len(t, validProxies, 1)
}

func TestRunPipeline_EmptyFetchResultIsNotCached(t *testing.T) {
	ctrl := gomock.NewController(t)
	cfg := basePipelineConfig()

	// The source serves a stub page (e.g. an ISP/RKN block page): zero items, no error.
	fetcherMock := mocks.NewMockFetcher(ctrl)
	fetcherMock.EXPECT().
		Fetch(gomock.Any(), expectedFetchSettings(cfg)).
		Return([]*fetcher.ProxyItem{}, nil)

	listCacheMock := mocks.NewMockListCache(ctrl)
	listCacheMock.EXPECT().
		Load(common.SourceProxyMania, common.ProxySOCKS5).
		Return(nil, usecase.ErrListCacheMiss)
	// Saving an empty list would pin zero proxies for the whole cache TTL.
	listCacheMock.EXPECT().Save(gomock.Any(), gomock.Any(), gomock.Any()).Times(0)

	validProxies, pipelineErr := usecase.RunPipeline(t.Context(), usecase.PipelineParams{
		Fetchers: []usecase.SourceFetcher{
			{Source: common.SourceProxyMania, Fetcher: fetcherMock},
		},
		Checker:   expectBatchEmpty(ctrl),
		Verifier:  mocks.NewMockProxyVerifier(ctrl),
		Config:    cfg,
		ListCache: listCacheMock,
	}, usecase.PipelineCallbacks{})

	require.NoError(t, pipelineErr)
	assert.Empty(t, validProxies)
}

func TestRunPipeline_EmptyCachedListIsTreatedAsMiss(t *testing.T) {
	ctrl := gomock.NewController(t)
	cfg := basePipelineConfig()

	fetchedItems := []*fetcher.ProxyItem{
		{Host: "7.7.7.7", Port: "8080", Type: common.ProxySOCKS5},
	}
	// A fresh fetch recovers after the cache previously stored an empty list.
	fetcherMock := mocks.NewMockFetcher(ctrl)
	fetcherMock.EXPECT().
		Fetch(gomock.Any(), expectedFetchSettings(cfg)).
		Return(fetchedItems, nil)

	listCacheMock := mocks.NewMockListCache(ctrl)
	listCacheMock.EXPECT().
		Load(common.SourceProxyMania, common.ProxySOCKS5).
		Return([]*fetcher.ProxyItem{}, nil)
	// The fresh non-empty fetch result must be persisted: it repairs the cache.
	listCacheMock.EXPECT().
		Save(common.SourceProxyMania, common.ProxySOCKS5, fetchedItems).
		Return(nil)

	verifierMock := mocks.NewMockProxyVerifier(ctrl)

	validProxies, pipelineErr := usecase.RunPipeline(t.Context(), usecase.PipelineParams{
		Fetchers: []usecase.SourceFetcher{
			{Source: common.SourceProxyMania, Fetcher: fetcherMock},
		},
		Checker:   expectBatchPassThrough(ctrl),
		Verifier:  verifierMock,
		Config:    cfg,
		ListCache: listCacheMock,
	}, usecase.PipelineCallbacks{})

	require.NoError(t, pipelineErr)
	require.Len(t, validProxies, 1)
}

func TestRunPipeline_CacheReadErrorFallsBackToFetch(t *testing.T) {
	ctrl := gomock.NewController(t)
	cfg := basePipelineConfig()

	fetcherMock := mocks.NewMockFetcher(ctrl)
	fetcherMock.EXPECT().
		Fetch(gomock.Any(), expectedFetchSettings(cfg)).
		Return([]*fetcher.ProxyItem{
			{Host: "5.5.5.5", Port: "8080", Type: common.ProxySOCKS5},
		}, nil)

	listCacheMock := mocks.NewMockListCache(ctrl)
	listCacheMock.EXPECT().
		Load(common.SourceProxyMania, common.ProxySOCKS5).
		Return(nil, errors.New("disk failure"))
	listCacheMock.EXPECT().
		Save(common.SourceProxyMania, common.ProxySOCKS5, gomock.Any()).
		Return(nil)

	verifierMock := mocks.NewMockProxyVerifier(ctrl)

	validProxies, pipelineErr := usecase.RunPipeline(t.Context(), usecase.PipelineParams{
		Fetchers: []usecase.SourceFetcher{
			{Source: common.SourceProxyMania, Fetcher: fetcherMock},
		},
		Checker:   expectBatchPassThrough(ctrl),
		Verifier:  verifierMock,
		Config:    cfg,
		ListCache: listCacheMock,
	}, usecase.PipelineCallbacks{})

	require.NoError(t, pipelineErr)
	require.Len(t, validProxies, 1)
}

func TestRunPipeline_FetchErrorWithFreshCacheKeepsScanAlive(t *testing.T) {
	ctrl := gomock.NewController(t)
	cfg := basePipelineConfig()

	// The source is down, but a fresh cached list keeps the pipeline usable.
	fetcherMock := mocks.NewMockFetcher(ctrl)
	fetcherMock.EXPECT().Fetch(gomock.Any(), gomock.Any()).Times(0)

	listCacheMock := mocks.NewMockListCache(ctrl)
	listCacheMock.EXPECT().
		Load(common.SourceProxyMania, common.ProxySOCKS5).
		Return([]*fetcher.ProxyItem{
			{Host: "6.6.6.6", Port: "8080", Type: common.ProxySOCKS5},
		}, nil)

	validProxies, pipelineErr := usecase.RunPipeline(t.Context(), usecase.PipelineParams{
		Fetchers: []usecase.SourceFetcher{
			{Source: common.SourceProxyMania, Fetcher: fetcherMock},
		},
		Checker:   expectBatchEmpty(ctrl),
		Verifier:  mocks.NewMockProxyVerifier(ctrl),
		Config:    cfg,
		ListCache: listCacheMock,
	}, usecase.PipelineCallbacks{})

	require.NoError(t, pipelineErr)
	assert.Empty(t, validProxies)
}
