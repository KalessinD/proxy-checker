package gui

import (
	"context"
	"fmt"
	"image/color"
	"proxy-checker/internal/cache"
	"proxy-checker/internal/common"
	"proxy-checker/internal/common/i18n"
	"proxy-checker/internal/config"
	"proxy-checker/internal/services"
	"proxy-checker/internal/sysproxy"
	"proxy-checker/internal/usecase"
	"sort"
	"strings"
	"sync"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/data/binding"
	"fyne.io/fyne/v2/lang"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
)

const (
	themeLight  = "light"
	themeDark   = "dark"
	themeSystem = "system"

	// cacheTTLRefreshInterval is how often the cache TTL indicator re-renders.
	cacheTTLRefreshInterval = time.Minute
)

type (
	ProxyItemWrapper struct {
		Source  string           `json:"source"`
		Host    string           `json:"host"`
		Port    string           `json:"port"`
		Type    common.ProxyType `json:"type"`
		Country string           `json:"country"`
		TCP     string           `json:"tcp"`
		HTTP    string           `json:"http"`
		TCPMs   int64            `json:"tcp_ms"`
		HTTPMs  int64            `json:"http_ms"`
		// IsUnavailable flags a row whose proxy failed the monitor's health
		// check: it renders with the unavailable background and its Apply
		// button is disabled. Fresh wrappers reset the flag on each new scan.
		IsUnavailable bool `json:"is_unavailable"`
	}

	// AppDependencies groups all external dependencies required to build the GUI application.
	// The cache must be provided by the caller (composition root), not created inside NewAppGUI.
	AppDependencies struct {
		FyneApp         fyne.App
		Cfg             *config.Config
		Logger          common.LoggerInterface
		Version         string
		PipelineRunner  usecase.PipelineRunner
		SysProxyManager sysproxy.SystemProxyManager
		Cache           cache.StorageInterface
		ListCache       usecase.ListCache
	}

	AppGUI struct {
		app     fyne.App
		window  fyne.Window
		cfg     *config.Config
		cache   cache.StorageInterface
		logger  common.LoggerInterface
		version string

		progress   binding.Float
		proxyItems []*ProxyItemWrapper

		pipelineRunner      usecase.PipelineRunner
		listCache           usecase.ListCache
		filteredProxyItems  []*ProxyItemWrapper
		countryFilterSelect *widget.Select
		sourceFilterSelect  *widget.Select

		activeCountryFilter string
		activeSourceFilter  string

		progressBar *widget.ProgressBar
		table       *widget.Table

		logRichText *widget.RichText
		logScroll   *container.Scroll
		logMutex    sync.Mutex

		sysProxyManager sysproxy.SystemProxyManager

		// Cached address of the proxy currently active at the OS level, so the
		// UI query paths (filter clicks) never block on external commands.
		activeProxyHost string
		activeProxyPort string

		highlightedRow    int
		isUpdatingFilters bool
		isDarkTheme       bool
		isGeoIPAvailable  bool
		geoIPResolver     common.GeoIPResolver

		customTargetURL string
		isCustomTarget  bool

		// TTL indicator state: the moment each source's cached results expire.
		cacheExpiry      map[common.Source]time.Time
		cacheExpiryMutex sync.Mutex
		cacheTTLLabel    *widget.Label
		ttlStopChan      chan struct{}

		cancelFunc context.CancelFunc

		// Monitor lifecycle: the background health-check worker
		// is started/stopped by a button; monitorMu guards start/stop and the
		// monitor pointer itself. Pool snapshots follow the result table.
		proxyMonitor  *services.ProxyMonitor
		monitorCancel context.CancelFunc
		monitorMu     sync.Mutex

		btnCancel      *widget.Button
		btnCheckSingle *widget.Button
		btnCheckList   *widget.Button
		btnSettings    *widget.Button
		switchProxy    *widget.Check
		monitorSwitch  *widget.Check
	}

	forcedVariantTheme struct {
		fyne.Theme
		variant fyne.ThemeVariant
	}
)

func (t *forcedVariantTheme) Color(name fyne.ThemeColorName, _ fyne.ThemeVariant) color.Color {
	return t.Theme.Color(name, t.variant)
}

func (g *AppGUI) initGeoIP(customPath string) {
	if g.geoIPResolver != nil {
		_ = g.geoIPResolver.Close()
		g.geoIPResolver = nil
		g.isGeoIPAvailable = false
	}

	if len(common.GeoIPData) > 0 {
		resolver, err := common.NewMaxMindDBResolverFromBytes(common.GeoIPData)
		if err == nil {
			g.geoIPResolver = resolver
			g.isGeoIPAvailable = true
			return
		}
		g.appendLog(common.LogLevelError, fmt.Sprintf("%s: %v\n", i18n.T("gui.settings.geoip_error"), err))
	}

	if customPath != "" {
		resolver, err := common.NewMaxMindDBResolverFromFile(customPath)
		if err == nil {
			g.geoIPResolver = resolver
			g.isGeoIPAvailable = true
			return
		}
		g.appendLog(common.LogLevelError, fmt.Sprintf("%s: %v\n", i18n.T("gui.settings.geoip_error"), err))
	}
}

// NewAppGUI builds the GUI application from the provided dependencies.
func NewAppGUI(deps AppDependencies) *AppGUI {
	registerFyneTranslations(deps.Logger)

	appGUI := &AppGUI{
		app:                 deps.FyneApp,
		window:              deps.FyneApp.NewWindow(common.AppName),
		cfg:                 deps.Cfg,
		logger:              deps.Logger,
		progress:            binding.NewFloat(),
		proxyItems:          make([]*ProxyItemWrapper, 0),
		filteredProxyItems:  make([]*ProxyItemWrapper, 0),
		activeCountryFilter: i18n.T("gui.filter_all"),
		activeSourceFilter:  i18n.T("gui.filter_all"),
		pipelineRunner:      deps.PipelineRunner,
		listCache:           deps.ListCache,
		cache:               deps.Cache,
		sysProxyManager:     deps.SysProxyManager,
		version:             deps.Version,
	}

	appGUI.window.Resize(fyne.NewSize(800, 600))
	appGUI.applyTheme(deps.Cfg.Theme)

	appGUI.initGeoIP(deps.Cfg.GeoIPDBPath)
	appGUI.initUIComponents()
	appGUI.loadSystemProxyState()

	return appGUI
}

// setupMainMenu initializes the top-level application menu bar.
func (g *AppGUI) setupMainMenu() {
	// fileMenu := fyne.NewMenu(i18n.T("gui.menu_file"))
	fileMenu := fyne.NewMenu(i18n.T("gui.menu_file"), fyne.NewMenuItem(i18n.T("gui.menu_settings"), func() {
		g.ShowSettingsScreen()
	}))

	aboutMenuItem := fyne.NewMenuItem(i18n.T("gui.menu_about"), func() {
		g.ShowAboutDialog()
	})

	helpMenu := fyne.NewMenu(i18n.T("gui.menu_help"), aboutMenuItem)

	g.window.SetMainMenu(fyne.NewMainMenu(fileMenu, helpMenu))
}

func (g *AppGUI) initUIComponents() {
	g.btnSettings = widget.NewButton(i18n.T("gui.btn_settings"), func() {
		g.ShowSettingsScreen()
	})

	g.monitorSwitch = widget.NewCheck("", func(checked bool) {
		if checked {
			g.startProxyMonitor()
		} else {
			g.stopProxyMonitor()
		}
		g.persistMonitorEnabled(checked)
	})

	g.switchProxy = widget.NewCheck("", func(checked bool) {
		if !g.sysProxyManager.IsSupported() {
			g.appendLog(common.LogLevelError, i18n.T("gui.sys_proxy_unsupported")+"\n")
			g.switchProxy.SetChecked(false)
			return
		}

		mode := sysproxy.ProxyModeNone
		if checked {
			mode = sysproxy.ProxyModeManual
		}

		if err := g.sysProxyManager.SetMode(mode); err != nil {
			g.appendLog(common.LogLevelError, fmt.Sprintf("%s: %v\n", i18n.T("gui.sys_proxy_error"), err))
			g.switchProxy.SetChecked(!checked)
		} else {
			g.appendLog(common.LogLevelInfo, fmt.Sprintf("%s: %s\n", i18n.T("gui.sys_proxy_mode_changed"), mode))

			if checked {
				g.restoreSystemProxyHighlight()
			} else {
				g.activeProxyHost = ""
				g.activeProxyPort = ""
				g.highlightProxyInList("", "")
			}
		}
	})

	g.btnCheckSingle = widget.NewButton(i18n.T("gui.btn_check_single"), func() {
		g.ShowSingleCheckScreen()
	})

	g.btnCheckList = widget.NewButton(i18n.T("gui.btn_check_list"), func() {
		go g.runBatchCheck()
	})

	g.btnCancel = widget.NewButton(i18n.T("gui.btn_cancel"), func() {
		if g.cancelFunc != nil {
			g.cancelFunc()
			g.appendLog(common.LogLevelInfo, i18n.T("gui.log_stopped")+"\n")
		}
	})
	g.btnCancel.Importance = widget.DangerImportance
	g.btnCancel.Disable()

	g.logRichText = widget.NewRichText()
	g.logRichText.Wrapping = fyne.TextWrapWord
	g.logScroll = container.NewScroll(g.logRichText)
}

func (g *AppGUI) loadSystemProxyState() {
	if !g.sysProxyManager.IsSupported() {
		g.switchProxy.Disable()
		return
	}

	currentMode, err := g.sysProxyManager.GetMode()
	if err != nil {
		g.appendLog(common.LogLevelError, fmt.Sprintf("%s: %v\n", i18n.T("gui.sys_proxy_status_error"), err))
	} else if currentMode == sysproxy.ProxyModeManual {
		g.switchProxy.SetChecked(true)
	}
}

func (g *AppGUI) appendLog(level common.LogLevel, text string) {
	// Empty messages produce neither a UI segment nor a log record.
	if text == "" {
		return
	}

	// The RichText panel concatenates inline segments into one paragraph, so a
	// message without a trailing newline would glue to the next entry. Every
	// log entry is therefore a full line regardless of what the caller passed.
	if !strings.HasSuffix(text, "\n") {
		text += "\n"
	}

	segmentStyle := widget.RichTextStyleInline
	if level == common.LogLevelError {
		segmentStyle.ColorName = theme.ColorNameError
	}

	// The mutex orders the queued UI mutations; the mutation itself must run on the Fyne app thread.
	g.logMutex.Lock()
	fyne.Do(func() {
		if g.logRichText != nil {
			g.logRichText.Segments = append(g.logRichText.Segments, &widget.TextSegment{
				Text:  text,
				Style: segmentStyle,
			})
			if g.logScroll != nil {
				g.logScroll.ScrollToBottom()
			}
			g.logRichText.Refresh()
		}
	})
	g.logMutex.Unlock()

	cleanText := strings.TrimSpace(text)
	if cleanText != "" {
		switch level {
		case common.LogLevelError:
			g.logger.Error(cleanText)
		case common.LogLevelWarn:
			g.logger.Warn(cleanText)
		case common.LogLevelInfo:
		default:
			g.logger.Info(cleanText)
		}
	}
}

func (g *AppGUI) applyTheme(themeName string) {
	switch strings.ToLower(themeName) {
	case themeLight:
		g.isDarkTheme = false
		g.app.Settings().SetTheme(&forcedVariantTheme{
			Theme:   theme.DefaultTheme(),
			variant: theme.VariantLight,
		})
	case themeDark:
		g.isDarkTheme = true
		g.app.Settings().SetTheme(&forcedVariantTheme{
			Theme:   theme.DefaultTheme(),
			variant: theme.VariantDark,
		})
	case themeSystem:
	default:
		g.isDarkTheme = false
		g.app.Settings().SetTheme(nil)
	}
}

// loadCacheForSources loads and merges data from cache for the specified sources and proxy type.
func (g *AppGUI) loadCacheForSources(sources []common.Source, proxyType common.ProxyType) {
	var allCachedItems []*services.ProxyItemFull

	for _, src := range sources {
		cachedItems, err := g.cache.Load(src, proxyType)
		if err != nil {
			g.appendLog(common.LogLevelError, fmt.Sprintf("%s: %v\n", i18n.T("gui.log_cache_error"), err))
			continue
		}
		allCachedItems = append(allCachedItems, cachedItems...)
	}

	deduped := g.deduplicateItems(allCachedItems)

	if len(deduped) == 0 {
		fyne.Do(func() {
			g.proxyItems = []*ProxyItemWrapper{}
			g.resetAndApplyFilter()
			g.updateMonitorPool()
		})
		return
	}

	items := g.mapToWrapper(deduped)

	fyne.Do(func() {
		g.proxyItems = items
		g.resetAndApplyFilter()
		g.updateMonitorPool()
	})

	if len(deduped) > 0 {
		g.appendLog(common.LogLevelInfo, fmt.Sprintf("%s: %d\n", i18n.T("gui.log_cache_loaded"), len(deduped)))
	}
}

// deduplicateItems removes duplicate proxies based on Host:Port combination.
func (g *AppGUI) deduplicateItems(items []*services.ProxyItemFull) []*services.ProxyItemFull {
	seen := make(map[string]struct{})
	var result []*services.ProxyItemFull
	for _, item := range items {
		key := item.Host + ":" + item.Port
		if _, exists := seen[key]; !exists {
			seen[key] = struct{}{}
			result = append(result, item)
		}
	}
	return result
}

func (g *AppGUI) mapToWrapper(items []*services.ProxyItemFull) []*ProxyItemWrapper {
	wrappers := make([]*ProxyItemWrapper, len(items))
	for i, item := range items {
		wrappers[i] = &ProxyItemWrapper{
			Source: string(item.Source),
			Host:   item.Host, Port: item.Port, Type: item.Type, Country: item.Country,
			TCP: item.CheckResult.ProxyLatencyStr, HTTP: item.CheckResult.ReqLatencyStr,
			TCPMs:  item.CheckResult.ProxyLatency.Milliseconds(),
			HTTPMs: item.CheckResult.ReqLatency.Milliseconds(),
		}
	}
	return wrappers
}

func (g *AppGUI) Run() {
	g.setupMainMenu()
	g.ShowMainScreen()

	g.loadCacheForSources(g.cfg.Sources, g.cfg.Type)
	g.restoreSystemProxyHighlight()
	g.restoreMonitorSwitchState()
	g.refreshCacheExpiry()
	g.startCacheTTLTimer()

	g.window.ShowAndRun()

	// The window is closed: stop the background goroutines. A pending
	// fyne.DoAndWait from an in-flight monitor tick runs inline once the
	// event loop drains (Fyne 2.8), so Stop() cannot deadlock here.
	g.stopProxyMonitor()
	g.stopCacheTTLTimer()
}

// refreshActiveProxyState queries and caches the address of the proxy currently
// active at the OS level. It must be called only from rare user-action paths
// (startup, proxy apply, manual switch toggling), never from per-click UI paths.
func (g *AppGUI) refreshActiveProxyState() {
	if !g.sysProxyManager.IsSupported() {
		g.activeProxyHost = ""
		g.activeProxyPort = ""
		return
	}

	host, port, err := g.sysProxyManager.GetActiveProxy()
	if err != nil {
		g.appendLog(common.LogLevelWarn, fmt.Sprintf("%s: %v\n", i18n.T("gui.sys_proxy_status_error"), err))
		return
	}

	g.activeProxyHost = host
	g.activeProxyPort = port
}

func (g *AppGUI) restoreSystemProxyHighlight() {
	g.refreshActiveProxyState()

	if g.activeProxyHost != "" && g.activeProxyPort != "" {
		g.highlightProxyInList(g.activeProxyHost, g.activeProxyPort)
	}
}

func (g *AppGUI) highlightProxyInList(host, port string) {
	g.highlightedRow = -1
	for i, item := range g.filteredProxyItems {
		if item.Host == host && item.Port == port {
			g.highlightedRow = i
			break
		}
	}
	if g.table != nil {
		g.table.Refresh()
	}
}

func (g *AppGUI) getTargetURL() string {
	if g.isCustomTarget && g.customTargetURL != "" {
		return g.customTargetURL
	}
	return g.cfg.DestAddr
}

// Run launches the GUI application assembled from the provided dependencies.
func Run(deps AppDependencies) {
	appGUI := NewAppGUI(deps)
	appGUI.Run()
}

// registerFyneTranslations patches Fyne 2.8 bundles that ship no ru translation
// for the Select placeholder, which otherwise logs a "Translation failure" on every start.
func registerFyneTranslations(logger common.LoggerInterface) {
	err := lang.AddTranslationsForLocale(
		[]byte(`{"(Select one)": "Выберите вариант"}`),
		fyne.Locale("ru"),
	)
	if err != nil {
		logger.Warnf("failed to register Fyne ru translations: %v", err)
	}
}

func (g *AppGUI) buildTargetSelector() (*widget.Select, *widget.Entry, *fyne.Container) {
	targetSites := []string{
		"google.com",
		"youtube.com",
		"chatgpt.com",
		"web.telegram.org",
		i18n.T("gui.single.custom_site"),
	}

	customEntry := widget.NewEntry()
	customEntry.SetPlaceHolder(i18n.T("gui.single.custom_placeholder"))
	customEntry.OnChanged = func(s string) { g.customTargetURL = s }

	customBox := container.NewVBox(widget.NewLabel(i18n.T("gui.single.enter_addr")), customEntry)
	customBox.Hide()

	targetSelect := widget.NewSelect(targetSites, func(s string) {
		if s == i18n.T("gui.single.custom_site") {
			g.isCustomTarget = true
			customBox.Show()
		} else {
			g.isCustomTarget = false
			g.cfg.DestAddr = s
			g.customTargetURL = ""
			customBox.Hide()
		}
	})
	targetSelect.PlaceHolder = i18n.T("gui.settings.target_placeholder")

	return targetSelect, customEntry, customBox
}

// restoreTargetSelectorState applies the current AppGUI state (isCustomTarget, customTargetURL, cfg.DestAddr)
// to the target selector widgets so they reflect the actual configuration.
func (g *AppGUI) restoreTargetSelectorState(targetSelect *widget.Select, customEntry *widget.Entry, customBox *fyne.Container) {
	customEntry.SetText(g.customTargetURL)

	if g.isCustomTarget {
		targetSelect.SetSelected(i18n.T("gui.single.custom_site"))
		customBox.Show()
	} else if g.cfg.DestAddr != "" {
		targetSelect.SetSelected(g.cfg.DestAddr)
	}
}

// resetAndApplyFilter updates the lists of available options for both filter
// dropdowns based on the current master proxy list and applies the filters.
func (g *AppGUI) resetAndApplyFilter() {
	g.isUpdatingFilters = true
	defer func() { g.isUpdatingFilters = false }()

	g.rebuildFilterSelectOptions(g.sourceFilterSelect, g.proxyItems, func(item *ProxyItemWrapper) string {
		return item.Source
	}, g.activeSourceFilter)

	g.rebuildFilterSelectOptions(g.countryFilterSelect, g.proxyItems, func(item *ProxyItemWrapper) string {
		return item.Country
	}, g.activeCountryFilter)

	g.activeSourceFilter = g.sourceFilterSelect.Selected
	g.activeCountryFilter = g.countryFilterSelect.Selected

	g.applyCombinedFilters()
}

// rebuildFilterSelectOptions extracts unique values from the proxy list using
// the provided extractor function, updates the select widget options,
// and restores the previously active selection if it remains valid.
func (g *AppGUI) rebuildFilterSelectOptions(
	selectWidget *widget.Select,
	items []*ProxyItemWrapper,
	extractor func(*ProxyItemWrapper) string,
	activeFilter string,
) {
	if selectWidget == nil {
		return
	}
	uniqueValues := make(map[string]struct{})
	for _, item := range items {
		uniqueValues[extractor(item)] = struct{}{}
	}

	values := make([]string, 0, len(uniqueValues))
	for val := range uniqueValues {
		values = append(values, val)
	}
	sort.Strings(values)

	options := append([]string{i18n.T("gui.filter_all")}, values...)
	selectWidget.SetOptions(options)

	isValid := false
	for _, opt := range options {
		if opt == activeFilter {
			isValid = true
			break
		}
	}

	if isValid {
		selectWidget.SetSelected(activeFilter)
	} else {
		selectWidget.SetSelected(i18n.T("gui.filter_all"))
	}

	selectWidget.Refresh()
}

// applyCombinedFilters filters the master proxy list by the active source and
// country selections and updates the highlighting index accordingly.
func (g *AppGUI) applyCombinedFilters() {
	filterAll := i18n.T("gui.filter_all")

	filtered := make([]*ProxyItemWrapper, 0)
	for _, item := range g.proxyItems {
		matchSource := g.activeSourceFilter == filterAll || g.activeSourceFilter == "" || item.Source == g.activeSourceFilter
		matchCountry := g.activeCountryFilter == filterAll || g.activeCountryFilter == "" || item.Country == g.activeCountryFilter

		if matchSource && matchCountry {
			filtered = append(filtered, item)
		}
	}

	g.filteredProxyItems = filtered
	g.updateHighlightingForFilteredItems()

	if g.table != nil {
		g.table.Refresh()
	}
}

// updateHighlightingForFilteredItems adjusts the highlighted row index
// based on the currently active system proxy and the filtered list.
func (g *AppGUI) updateHighlightingForFilteredItems() {
	if !g.sysProxyManager.IsSupported() {
		g.highlightedRow = -1
		return
	}

	g.highlightedRow = -1
	for i, item := range g.filteredProxyItems {
		if item.Host == g.activeProxyHost && item.Port == g.activeProxyPort {
			g.highlightedRow = i
			break
		}
	}
}

// filterBySource returns a list of proxy items filtered only by the specified source.
// This is used to build the correct list of options for the dependent (country) filter.
func (g *AppGUI) filterBySource(source string) []*ProxyItemWrapper {
	filterAll := i18n.T("gui.filter_all")
	var result []*ProxyItemWrapper
	for _, item := range g.proxyItems {
		if source == filterAll || source == "" || item.Source == source {
			result = append(result, item)
		}
	}
	return result
}

// filterByCountry returns a list of proxy items filtered only by the specified country.
// This is used to build the correct list of options for the dependent (source) filter.
func (g *AppGUI) filterByCountry(country string) []*ProxyItemWrapper {
	filterAll := i18n.T("gui.filter_all")
	var result []*ProxyItemWrapper
	for _, item := range g.proxyItems {
		if country == filterAll || country == "" || item.Country == country {
			result = append(result, item)
		}
	}
	return result
}

// handleSourceFilterChange updates the active source filter and synchronizes
// the country filter options based on items belonging ONLY to the new source.
func (g *AppGUI) handleSourceFilterChange(selected string) {
	if g.isUpdatingFilters {
		return
	}
	g.activeSourceFilter = selected

	// Get items filtered ONLY by the new source to extract all available countries
	sourceOnlyItems := g.filterBySource(g.activeSourceFilter)

	g.syncDependentFilter(
		g.countryFilterSelect,
		sourceOnlyItems,
		func(item *ProxyItemWrapper) string { return item.Country },
		&g.activeCountryFilter,
	)
}

// handleCountryFilterChange updates the active country filter and synchronizes
// the source filter options based on items belonging ONLY to the new country.
func (g *AppGUI) handleCountryFilterChange(selected string) {
	if g.isUpdatingFilters {
		return
	}
	g.activeCountryFilter = selected

	// Get items filtered ONLY by the new country to extract all available sources
	countryOnlyItems := g.filterByCountry(g.activeCountryFilter)

	g.syncDependentFilter(
		g.sourceFilterSelect,
		countryOnlyItems,
		func(item *ProxyItemWrapper) string { return item.Source },
		&g.activeSourceFilter,
	)
}

// syncDependentFilter rebuilds the options for a filter dropdown based on the
// provided intermediate list. If the previously selected option is no longer
// available, it resets the filter to "All". It always triggers applyCombinedFilters
// at the end to ensure the table reflects the final primary + dependent state.
func (g *AppGUI) syncDependentFilter(
	selectWidget *widget.Select,
	intermediateItems []*ProxyItemWrapper,
	extractor func(*ProxyItemWrapper) string,
	activeFilter *string,
) {
	g.isUpdatingFilters = true
	defer func() { g.isUpdatingFilters = false }()

	g.rebuildFilterSelectOptions(selectWidget, intermediateItems, extractor, *activeFilter)

	newSelected := selectWidget.Selected
	if newSelected != *activeFilter {
		*activeFilter = newSelected
	}

	// Always re-apply combined filters to update the table.
	// This is required even if the dependent selection didn't change,
	// because the primary filter (e.g., Source) might have changed.
	g.applyCombinedFilters()
}
