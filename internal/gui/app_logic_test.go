// nolint testpackage
package gui

import (
	"proxy-checker/internal/common"
	"proxy-checker/internal/common/i18n"
	"proxy-checker/internal/config"
	"proxy-checker/internal/services"
	"testing"

	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

func TestAppendLog_EnsuresTrailingNewline(t *testing.T) {
	testApp := test.NewApp()
	defer testApp.Quit()

	cfg := config.DefaultConfig()
	logger := common.NewZapLogger(zap.NewNop().Sugar())
	g := NewAppGUI(newTestDependencies(testApp, cfg, logger))
	g.ShowMainScreen()

	// A message without a newline must be terminated: the RichText panel
	// concatenates inline segments, so an unterminated entry would glue to
	// the next one (the monitor notifiers used to log like this).
	g.logRichText.Segments = nil
	g.appendLog(common.LogLevelWarn, "unterminated line")

	require.Len(t, g.logRichText.Segments, 1)
	segment := g.logRichText.Segments[0].(*widget.TextSegment)
	assert.Equal(t, "unterminated line\n", segment.Text)

	// A caller that already terminates the message must not get a second one.
	g.logRichText.Segments = nil
	g.appendLog(common.LogLevelInfo, "terminated\n")
	segment = g.logRichText.Segments[0].(*widget.TextSegment)
	assert.Equal(t, "terminated\n", segment.Text)

	// An empty message must not append a blank segment.
	g.logRichText.Segments = nil
	g.appendLog(common.LogLevelInfo, "")
	assert.Empty(t, g.logRichText.Segments)

	// Two consecutive unterminated entries must stay on separate lines: this
	// is the exact shape the monitor produced before the fix.
	g.logRichText.Segments = nil
	g.appendLog(common.LogLevelInfo, "first entry")
	g.appendLog(common.LogLevelError, "second entry")

	require.Len(t, g.logRichText.Segments, 2)
	firstSegment := g.logRichText.Segments[0].(*widget.TextSegment)
	secondSegment := g.logRichText.Segments[1].(*widget.TextSegment)
	assert.Equal(t, "first entry\n", firstSegment.Text)
	assert.Equal(t, "second entry\n", secondSegment.Text)
}

func TestMapToWrapper_Success(t *testing.T) {
	testApp := test.NewApp()
	defer testApp.Quit()

	cfg := config.DefaultConfig()
	logger := common.NewZapLogger(zap.NewNop().Sugar())
	g := NewAppGUI(newTestDependencies(testApp, cfg, logger))

	inputItems := []*services.ProxyItemFull{
		{
			ProxyItem:   services.ProxyItem{Host: "1.1.1.1", Port: "8080", Type: common.ProxySOCKS5, Country: "US", Source: common.SourceProxyMania},
			CheckResult: services.Result{ProxyLatencyStr: "10ms", ReqLatencyStr: "20ms"},
		},
		{
			ProxyItem:   services.ProxyItem{Host: "2.2.2.2", Port: "3128", Type: common.ProxyHTTP, Country: "GB"},
			CheckResult: services.Result{ProxyLatencyStr: "N/A", ReqLatencyStr: "N/A"},
		},
	}

	wrappers := g.mapToWrapper(inputItems)

	require.Len(t, wrappers, 2, "Must map exactly 2 items")

	assert.Equal(t, "proxymania", wrappers[0].Source)
	assert.Equal(t, "1.1.1.1", wrappers[0].Host)
	assert.Equal(t, "8080", wrappers[0].Port)
	assert.Equal(t, common.ProxySOCKS5, wrappers[0].Type)
	assert.Equal(t, "US", wrappers[0].Country)
	assert.Equal(t, "10ms", wrappers[0].TCP)
	assert.Equal(t, "20ms", wrappers[0].HTTP)

	assert.Equal(t, "2.2.2.2", wrappers[1].Host)
	assert.Equal(t, "N/A", wrappers[1].TCP)
}

func TestMapToWrapper_EmptySlice(t *testing.T) {
	testApp := test.NewApp()
	defer testApp.Quit()

	cfg := config.DefaultConfig()
	logger := common.NewZapLogger(zap.NewNop().Sugar())
	g := NewAppGUI(newTestDependencies(testApp, cfg, logger))

	wrappers := g.mapToWrapper([]*services.ProxyItemFull{})

	require.Empty(t, wrappers, "Empty input must return empty slice")
}

func TestApplyTheme_NoPanics(t *testing.T) {
	testApp := test.NewApp()
	defer testApp.Quit()

	cfg := config.DefaultConfig()
	logger := common.NewZapLogger(zap.NewNop().Sugar())
	g := NewAppGUI(newTestDependencies(testApp, cfg, logger))

	themes := []string{"light", "dark", "system", "unknown_theme_fallback"}

	for _, themeName := range themes {
		t.Run(themeName, func(t *testing.T) {
			assert.NotPanics(t, func() {
				g.applyTheme(themeName)
			}, "Applying theme must not panic on any string input")
		})
	}
}

func TestDeduplicateItems(t *testing.T) {
	testApp := test.NewApp()
	defer testApp.Quit()

	cfg := config.DefaultConfig()
	logger := common.NewZapLogger(zap.NewNop().Sugar())
	g := NewAppGUI(newTestDependencies(testApp, cfg, logger))

	items := []*services.ProxyItemFull{
		{ProxyItem: services.ProxyItem{Host: "1.1.1.1", Port: "8080"}},
		{ProxyItem: services.ProxyItem{Host: "1.1.1.1", Port: "8080"}},
		{ProxyItem: services.ProxyItem{Host: "2.2.2.2", Port: "8080"}},
	}

	result := g.deduplicateItems(items)

	require.Len(t, result, 2, "Must remove exact duplicates based on Host:Port")
	assert.Equal(t, "1.1.1.1", result[0].Host)
	assert.Equal(t, "2.2.2.2", result[1].Host)
}

func TestGetTargetURL_CustomTarget(t *testing.T) {
	testApp := test.NewTempApp(t)
	defer testApp.Quit()

	cfg := config.DefaultConfig()
	logger := common.NewZapLogger(zap.NewNop().Sugar())
	g := NewAppGUI(newTestDependencies(testApp, cfg, logger))

	// When custom target is active, it must override config
	g.isCustomTarget = true
	g.customTargetURL = "custom.com"

	actualURL := g.getTargetURL()
	assert.Equal(t, "custom.com", actualURL, "Must return custom URL when isCustomTarget is true")

	// When custom target is inactive, it must return config value
	g.isCustomTarget = false
	g.cfg.DestAddr = "default.com"

	actualURL = g.getTargetURL()
	assert.Equal(t, "default.com", actualURL, "Must return config DestAddr when isCustomTarget is false")
}

func TestHighlightProxyInList_Found(t *testing.T) {
	testApp := test.NewTempApp(t)
	defer testApp.Quit()

	cfg := config.DefaultConfig()
	logger := common.NewZapLogger(zap.NewNop().Sugar())
	g := NewAppGUI(newTestDependencies(testApp, cfg, logger))

	g.proxyItems = []*ProxyItemWrapper{
		{Host: "1.1.1.1", Port: "8080"},
		{Host: "2.2.2.2", Port: "3128"},
		{Host: "3.3.3.3", Port: "1080"},
	}

	g.filteredProxyItems = g.proxyItems

	g.highlightProxyInList("2.2.2.2", "3128")

	assert.Equal(t, 1, g.highlightedRow, "Must update highlightedRow to the correct index")
}

func TestHighlightProxyInList_NotFound(t *testing.T) {
	testApp := test.NewTempApp(t)
	defer testApp.Quit()

	cfg := config.DefaultConfig()
	logger := common.NewZapLogger(zap.NewNop().Sugar())
	g := NewAppGUI(newTestDependencies(testApp, cfg, logger))

	g.proxyItems = []*ProxyItemWrapper{
		{Host: "1.1.1.1", Port: "8080"},
	}

	g.filteredProxyItems = g.proxyItems

	g.highlightProxyInList("9.9.9.9", "9999")

	assert.Equal(t, -1, g.highlightedRow, "Must set highlightedRow to -1 if proxy is not found")
}

func TestRebuildFilterSelectOptions_ExtractsUniqueValues(t *testing.T) {
	testApp := test.NewTempApp(t)
	defer testApp.Quit()

	cfg := config.DefaultConfig()
	logger := common.NewZapLogger(zap.NewNop().Sugar())
	g := NewAppGUI(newTestDependencies(testApp, cfg, logger))

	g.proxyItems = []*ProxyItemWrapper{
		{Host: "1.1.1.1", Port: "8080", Country: "US", Source: "proxymania"},
		{Host: "2.2.2.2", Port: "8080", Country: "GB", Source: "thespeedx"},
		{Host: "3.3.3.3", Port: "8080", Country: "US", Source: "proxymania"},
		{Host: "4.4.4.4", Port: "8080", Country: i18n.T("common.na"), Source: "thespeedx"},
	}
	g.countryFilterSelect = widget.NewSelect(nil, nil)

	g.rebuildFilterSelectOptions(g.countryFilterSelect, g.proxyItems, func(item *ProxyItemWrapper) string {
		return item.Country
	}, i18n.T("gui.filter_all"))

	assert.Contains(t, g.countryFilterSelect.Options, i18n.T("gui.filter_all"))
	assert.Contains(t, g.countryFilterSelect.Options, "US")
	assert.Contains(t, g.countryFilterSelect.Options, "GB")
	assert.Contains(t, g.countryFilterSelect.Options, i18n.T("common.na"))
	assert.Equal(t, i18n.T("gui.filter_all"), g.countryFilterSelect.Selected)

	// Verify sorting
	allIndex := indexOf(g.countryFilterSelect.Options, i18n.T("gui.filter_all"))
	assert.Equal(t, 0, allIndex, "'All' must be the first option")
}

func TestApplyCombinedFilters_AllOption(t *testing.T) {
	testApp := test.NewTempApp(t)
	defer testApp.Quit()

	cfg := config.DefaultConfig()
	logger := common.NewZapLogger(zap.NewNop().Sugar())
	g := NewAppGUI(newTestDependencies(testApp, cfg, logger))

	g.proxyItems = []*ProxyItemWrapper{
		{Host: "1.1.1.1", Port: "8080", Country: "US", Source: "proxymania"},
		{Host: "2.2.2.2", Port: "8080", Country: "GB", Source: "thespeedx"},
	}
	g.filteredProxyItems = g.proxyItems

	g.activeSourceFilter = i18n.T("gui.filter_all")
	g.activeCountryFilter = i18n.T("gui.filter_all")
	g.applyCombinedFilters()

	assert.Len(t, g.filteredProxyItems, 2, "All items must be present when 'All' is selected")
}

func TestApplyCombinedFilters_SingleCriteria(t *testing.T) {
	testApp := test.NewTempApp(t)
	defer testApp.Quit()

	cfg := config.DefaultConfig()
	logger := common.NewZapLogger(zap.NewNop().Sugar())
	g := NewAppGUI(newTestDependencies(testApp, cfg, logger))

	g.proxyItems = []*ProxyItemWrapper{
		{Host: "1.1.1.1", Port: "8080", Country: "US", Source: "proxymania"},
		{Host: "2.2.2.2", Port: "8080", Country: "GB", Source: "thespeedx"},
		{Host: "3.3.3.3", Port: "8080", Country: "US", Source: "thespeedx"},
	}
	g.filteredProxyItems = g.proxyItems

	g.activeSourceFilter = i18n.T("gui.filter_all")
	g.activeCountryFilter = "US"
	g.applyCombinedFilters()

	require.Len(t, g.filteredProxyItems, 2, "Only US items must remain")
	assert.Equal(t, "1.1.1.1", g.filteredProxyItems[0].Host)
	assert.Equal(t, "3.3.3.3", g.filteredProxyItems[1].Host)
}

func TestHighlightProxyInList_FilteredScenarios(t *testing.T) {
	testApp := test.NewTempApp(t)
	defer testApp.Quit()

	cfg := config.DefaultConfig()
	logger := common.NewZapLogger(zap.NewNop().Sugar())
	g := NewAppGUI(newTestDependencies(testApp, cfg, logger))

	g.filteredProxyItems = []*ProxyItemWrapper{
		{Host: "1.1.1.1", Port: "8080"},
		{Host: "2.2.2.2", Port: "3128"},
	}

	// Scenario 1: Proxy is in the filtered list
	g.highlightProxyInList("2.2.2.2", "3128")
	assert.Equal(t, 1, g.highlightedRow, "Must highlight correct index in filtered list")

	// Scenario 2: Proxy is filtered out
	g.highlightProxyInList("9.9.9.9", "9999")
	assert.Equal(t, -1, g.highlightedRow, "Must reset highlighting if proxy is not in filtered list")
}

func TestApplyCombinedFilters_MultipleCriteria(t *testing.T) {
	testApp := test.NewTempApp(t)
	defer testApp.Quit()

	cfg := config.DefaultConfig()
	logger := common.NewZapLogger(zap.NewNop().Sugar())
	g := NewAppGUI(newTestDependencies(testApp, cfg, logger))

	g.countryFilterSelect = widget.NewSelect(nil, nil)

	g.proxyItems = []*ProxyItemWrapper{
		{Host: "1.1.1.1", Port: "8080", Country: "US", Source: "proxymania"},
		{Host: "2.2.2.2", Port: "8080", Country: "US", Source: "thespeedx"},
		{Host: "3.3.3.3", Port: "8080", Country: "GB", Source: "proxymania"},
		{Host: "4.4.4.4", Port: "8080", Country: "GB", Source: "thespeedx"},
	}
	g.filteredProxyItems = g.proxyItems

	// Filter by US AND proxymania
	g.activeSourceFilter = "proxymania"
	g.activeCountryFilter = "US"
	g.applyCombinedFilters()

	require.Len(t, g.filteredProxyItems, 1, "Must return exactly one proxy matching both filters")
	assert.Equal(t, "1.1.1.1", g.filteredProxyItems[0].Host)
}

func TestSyncDependentFilter_ResetsInvalidSelection(t *testing.T) {
	testApp := test.NewTempApp(t)
	defer testApp.Quit()

	cfg := config.DefaultConfig()
	logger := common.NewZapLogger(zap.NewNop().Sugar())
	g := NewAppGUI(newTestDependencies(testApp, cfg, logger))

	g.countryFilterSelect = widget.NewSelect(nil, nil)

	g.proxyItems = []*ProxyItemWrapper{
		{Host: "1.1.1.1", Port: "8080", Country: "US", Source: "proxymania"},
		{Host: "2.2.2.2", Port: "8080", Country: "GB", Source: "thespeedx"},
	}
	g.filteredProxyItems = g.proxyItems

	// Setup: User previously selected "US", but now filters by "thespeedx" (which only has "GB")
	g.activeSourceFilter = "thespeedx"
	g.activeCountryFilter = "US"
	g.applyCombinedFilters()

	require.Len(t, g.filteredProxyItems, 0, "Combined filter must leave 0 items if country is missing in the selected source")

	// Sync country dropdown. "US" is no longer valid in the empty filtered list.
	g.syncDependentFilter(
		g.countryFilterSelect,
		g.filteredProxyItems,
		func(item *ProxyItemWrapper) string { return item.Country },
		&g.activeCountryFilter,
	)

	// Assert that the dependent filter was automatically reset to "All"
	assert.Equal(t, i18n.T("gui.filter_all"), g.activeCountryFilter, "Must reset to All if selection becomes invalid")

	// Assert that the table was re-filtered correctly with the new "All" state (thespeedx + All)
	require.Len(t, g.filteredProxyItems, 1, "Table must contain the thespeedx item when country is reset to All")
}

func TestSyncDependentFilter_KeepsValidSelection(t *testing.T) {
	testApp := test.NewTempApp(t)
	defer testApp.Quit()

	cfg := config.DefaultConfig()
	logger := common.NewZapLogger(zap.NewNop().Sugar())
	g := NewAppGUI(newTestDependencies(testApp, cfg, logger))

	g.countryFilterSelect = widget.NewSelect(nil, nil)

	g.proxyItems = []*ProxyItemWrapper{
		{Host: "1.1.1.1", Port: "8080", Country: "US", Source: "proxymania"},
		{Host: "2.2.2.2", Port: "8080", Country: "US", Source: "thespeedx"},
	}
	g.filteredProxyItems = g.proxyItems

	// Setup: Both filters active, but "US" exists in both sources
	g.activeSourceFilter = "proxymania"
	g.activeCountryFilter = "US"
	g.applyCombinedFilters()

	// Sync country dropdown. "US" is still valid in the filtered list.
	g.syncDependentFilter(
		g.countryFilterSelect,
		g.filteredProxyItems,
		func(item *ProxyItemWrapper) string { return item.Country },
		&g.activeCountryFilter,
	)

	assert.Equal(t, "US", g.activeCountryFilter, "Must keep selection if it remains valid")
}

// indexOf is a test helper to find the index of a string in a slice.
func indexOf(slice []string, item string) int {
	for i, v := range slice {
		if v == item {
			return i
		}
	}
	return -1
}
