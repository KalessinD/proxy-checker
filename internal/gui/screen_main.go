package gui

import (
	"context"
	"fmt"
	"proxy-checker/internal/common"
	"proxy-checker/internal/common/i18n"
	"proxy-checker/internal/fetcher"
	"proxy-checker/internal/services"
	"proxy-checker/internal/usecase"
	"sort"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/widget"
)

// ShowMainScreen assembles the main screen from dedicated builder helpers.
func (g *AppGUI) ShowMainScreen() {
	g.buildMainActionButtons()
	buttonsContainer := g.buildMainControlsBar()
	topBox := g.buildMainTopPanel()
	paddedTable := g.buildMainTableArea()

	content := container.NewBorder(
		topBox,
		buttonsContainer,
		nil,
		nil,
		paddedTable,
	)

	g.window.SetContent(content)
}

// buildMainActionButtons creates the top action buttons and applies the initial UI state.
func (g *AppGUI) buildMainActionButtons() {
	g.btnSettings = widget.NewButton(i18n.T("gui.btn_settings"), func() { g.ShowSettingsScreen() })
	g.btnCheckSingle = widget.NewButton(i18n.T("gui.btn_check_single"), func() { g.ShowSingleCheckScreen() })
	g.btnCheckList = widget.NewButton(i18n.T("gui.btn_check_list"), func() { go g.runBatchCheck() })
	g.btnCancel = widget.NewButton(i18n.T("gui.btn_cancel"), func() {
		if g.cancelFunc != nil {
			g.cancelFunc()
			g.appendLog(common.LogLevelInfo, i18n.T("gui.log_stopped")+"\n")
		}
	})
	g.btnCancel.Importance = widget.DangerImportance

	if g.cancelFunc != nil {
		g.setUIState(true)
	} else {
		g.setUIState(false)
	}
}

// buildMainControlsBar assembles the bottom bar with the settings/system-proxy
// side and the action buttons. The cache TTL indicator sits above the settings
// button: that is where the user expects the "data freshness" hint.
func (g *AppGUI) buildMainControlsBar() fyne.CanvasObject {
	rightButtons := container.NewHBox(
		g.btnCancel,
		g.btnCheckSingle,
		g.btnCheckList,
	)

	g.cacheTTLLabel = widget.NewLabel("")
	g.updateCacheTTLLabel()

	var leftSide fyne.CanvasObject
	if g.sysProxyManager.IsSupported() {
		proxyLabel := widget.NewLabelWithStyle(i18n.T("gui.label_sys_proxy"), fyne.TextAlignLeading, fyne.TextStyle{Bold: true})

		alignedLabel := newVPad(proxyLabel)
		borderedSwitch := newBorderedBox(g.switchProxy)
		alignedSwitch := newVPad(borderedSwitch)

		leftSide = container.NewVBox(
			g.cacheTTLLabel,
			container.NewHBox(
				g.btnSettings,
				alignedLabel,
				alignedSwitch,
				newVPad(widget.NewLabelWithStyle(i18n.T("gui.label_monitoring"), fyne.TextAlignLeading, fyne.TextStyle{Bold: true})),
				newVPad(newBorderedBox(g.monitorSwitch)),
			),
		)
	} else {
		leftSide = container.NewVBox(g.cacheTTLLabel, g.btnSettings)
	}

	buttonsBar := container.NewBorder(nil, nil, leftSide, rightButtons)
	return container.NewVBox(
		widget.NewLabel(""),
		container.NewPadded(buttonsBar),
	)
}

// buildMainTopPanel assembles the GeoIP warning, log area, source/country filters and progress bar.
func (g *AppGUI) buildMainTopPanel() *fyne.Container {
	progressBar := widget.NewProgressBarWithData(g.progress)
	g.progressBar = progressBar

	topBox := container.NewVBox()

	if !g.isGeoIPAvailable {
		warnLabel := widget.NewLabel(i18n.T("gui.warn_no_geoip"))
		warnLabel.Wrapping = fyne.TextWrapWord
		topBox.Add(warnLabel)
		topBox.Add(widget.NewSeparator())
	}

	topBox.Add(widget.NewLabel(i18n.T("gui.label_logs")))
	logArea := newMinSizeWidget(g.logScroll, fyne.NewSize(0, 150))

	g.sourceFilterSelect = widget.NewSelect([]string{i18n.T("gui.filter_all")}, func(selected string) {
		g.handleSourceFilterChange(selected)
	})
	g.sourceFilterSelect.PlaceHolder = i18n.T("gui.header_source")

	g.countryFilterSelect = widget.NewSelect([]string{i18n.T("gui.filter_all")}, func(selected string) {
		g.handleCountryFilterChange(selected)
	})
	g.countryFilterSelect.PlaceHolder = i18n.T("gui.header_country")

	g.resetAndApplyFilter()

	filterContainer := container.NewHBox(
		widget.NewLabel(i18n.T("gui.header_source")+":"),
		g.sourceFilterSelect,
		widget.NewLabel(i18n.T("gui.header_country")+":"),
		g.countryFilterSelect,
	)

	topBox.Add(logArea)
	topBox.Add(filterContainer)
	topBox.Add(widget.NewLabel(i18n.T("gui.label_progress")))
	topBox.Add(progressBar)

	return topBox
}

// buildMainTableArea creates the sortable results table wrapped for resizing.
func (g *AppGUI) buildMainTableArea() fyne.CanvasObject {
	g.table = g.createResultTable()

	tableHeader, _ := g.buildSortableHeader(g.sysProxyManager.IsSupported())

	scalableTable := newResizableTable(
		g.table,
		tableHeader,
		g.sysProxyManager.IsSupported(),
		float32(g.cfg.MinWidth),
		float32(g.cfg.MinHeight),
	)

	return container.NewPadded(scalableTable)
}

func (g *AppGUI) setUIState(running bool) {
	if running {
		g.btnCheckList.Disable()
		g.btnCheckSingle.Disable()
		g.btnCancel.Enable()
	} else {
		g.btnCheckList.Enable()
		g.btnCheckSingle.Enable()
		g.btnCancel.Disable()
		g.cancelFunc = nil
	}
}

func (g *AppGUI) runBatchCheck() {
	fyne.DoAndWait(func() {
		if g.logRichText != nil {
			g.logRichText.Segments = nil
			g.logRichText.Refresh()
		}
	})

	fyne.DoAndWait(func() {
		g.appendLog(common.LogLevelInfo, i18n.T("gui.log_preparing")+"\n")
		_ = g.progress.Set(0)
		g.progressBar.Show()
	})

	ctx, cancel := context.WithCancel(context.Background())
	g.cancelFunc = cancel

	fyne.DoAndWait(func() {
		g.setUIState(true)
	})
	defer fyne.DoAndWait(func() {
		g.setUIState(false)
		g.progressBar.Hide()
	})

	sourcesStr := strings.Join(common.SourcesToStrings(g.cfg.Sources), ", ")
	g.appendLog(common.LogLevelInfo, fmt.Sprintf("%s: %s...\n", i18n.T("gui.log_fetching"), sourcesStr))

	fetchers := make([]usecase.SourceFetcher, 0, len(g.cfg.Sources))
	for _, src := range g.cfg.Sources {
		fetchers = append(fetchers, usecase.SourceFetcher{
			Source:  src,
			Fetcher: fetcher.NewFetcher(src, g.logger),
		})
	}
	verifierInstance := services.NewDefaultVerifier()

	pipelineParams := usecase.PipelineParams{
		Fetchers:  fetchers,
		Verifier:  verifierInstance,
		Config:    usecase.NewPipelineConfig(g.cfg),
		Resolver:  g.geoIPResolver,
		ListCache: g.listCache,
	}

	validProxies, err := g.pipelineRunner.Run(ctx, pipelineParams, usecase.PipelineCallbacks{
		OnFetched: func(fetchStats usecase.FetchStats) {
			g.logFetchStats(fetchStats)
		},
		OnProgress: func(current, total int) {
			if ctx.Err() == nil {
				fyne.Do(func() {
					_ = g.progress.Set(float64(current) / float64(total))
				})
			}
		},
	})
	if err != nil {
		g.appendLog(common.LogLevelError, fmt.Sprintf("%s: %v", i18n.T("gui.log_fetch_error"), err))
		return
	}

	guiItems := g.mapToWrapper(validProxies)

	fyne.Do(func() {
		g.proxyItems = guiItems
		g.resetAndApplyFilter()
		g.updateMonitorPool()
	})

	if ctx.Err() != nil {
		g.appendLog(common.LogLevelInfo, i18n.T("gui.log_stopped")+"\n")
	} else {
		g.persistScanResults(validProxies)
	}
	fyne.Do(func() {
		_ = g.progress.Set(1.0)
	})
}

// logFetchStats writes the per-source breakdown of fetched proxies followed by the grand total.
func (g *AppGUI) logFetchStats(fetchStats usecase.FetchStats) {
	for _, sourceStat := range fetchStats.PerSource {
		if sourceStat.Count == 0 {
			g.appendLog(common.LogLevelWarn, fmt.Sprintf("%s [%s]\n", i18n.T("gui.log_source_empty"), sourceStat.Source))
			continue
		}
		g.appendLog(common.LogLevelInfo, fmt.Sprintf("%s: %d\n", sourceStat.Source, sourceStat.Count))
	}
	g.appendLog(common.LogLevelInfo, fmt.Sprintf("%s: %d...\n", i18n.T("gui.log_found"), fetchStats.Total))
}

// persistScanResults saves scan output to the per-source cache and sends a completion notification.
func (g *AppGUI) persistScanResults(validProxies []*services.ProxyItemFull) {
	g.appendLog(common.LogLevelInfo, fmt.Sprintf("%s: %d\n", i18n.T("gui.log_done"), len(validProxies)))

	for _, src := range g.cfg.Sources {
		var srcProxies []*services.ProxyItemFull
		for _, p := range validProxies {
			if p.Source == src {
				srcProxies = append(srcProxies, p)
			}
		}

		var err error
		if len(srcProxies) > 0 {
			err = g.cache.Save(src, g.cfg.Type, srcProxies, g.cfg.CacheTTL)
		}
		if err != nil {
			g.appendLog(common.LogLevelError, fmt.Sprintf("%s: %v\n", i18n.T("gui.log_cache_error"), err))
		}
	}
	g.appendLog(common.LogLevelInfo, i18n.T("gui.log_cache_saved")+"\n")

	g.sendNotificationIfNotActive(
		i18n.T("gui.notify_scan_done_title"),
		fmt.Sprintf("%s: %d", i18n.T("gui.log_done"), len(validProxies)),
	)

	// Results were just persisted: re-read the expiry from the cache of record.
	g.refreshCacheExpiry()
}

// Send system notification only if the window is not in focus
func (g *AppGUI) sendNotificationIfNotActive(title, message string) {
	if g.window.Canvas().Focused() == nil {
		g.sendSystemNotification(title, message)
	}
}

// sendSystemNotification safely sends a system notification.
func (g *AppGUI) sendSystemNotification(title, content string) {
	notification := fyne.NewNotification(title, content)
	fyne.CurrentApp().SendNotification(notification)
}

func (g *AppGUI) createResultTable() *widget.Table {
	cols := 7
	if g.sysProxyManager.IsSupported() {
		cols = 8
	}

	table := widget.NewTable(
		func() (int, int) {
			return len(g.filteredProxyItems), cols
		},
		func() fyne.CanvasObject {
			return newTableCell(g.app.Clipboard())
		},
		func(id widget.TableCellID, cell fyne.CanvasObject) {
			if id.Row < 0 || id.Row >= len(g.filteredProxyItems) || id.Col >= cols {
				return
			}

			item := g.filteredProxyItems[id.Row]

			tc, ok := cell.(*tableCell)
			if !ok {
				return
			}

			if g.sysProxyManager.IsSupported() && id.Col == 7 {
				h := item.Host
				pt := item.Port
				t := item.Type
				tc.updateButton(func() {
					// The error is already logged inside applySystemProxy.
					_ = g.applySystemProxy(h, pt, string(t))
				})
				// Both branches are always explicit: table cells are recycled
				// across rows, so a stale Disabled state would leak between rows.
				if item.IsUnavailable {
					tc.btn.Disable()
				} else {
					tc.btn.Enable()
				}
				return
			}

			var text string
			switch id.Col {
			case 0:
				text = item.Source
			case 1:
				text = item.Host
			case 2:
				text = item.Port
			case 3:
				text = string(item.Type)
			case 4:
				text = item.Country
			case 5:
				text = item.TCP
			case 6:
				text = item.HTTP
			}

			tc.updateText(text)

			switch {
			case item.IsUnavailable:
				tc.setUnavailable(g.isDarkTheme)
			case id.Row == g.highlightedRow:
				tc.setHighlighted(true, g.isDarkTheme)
			default:
				tc.setHighlighted(false, g.isDarkTheme)
			}
		},
	)

	return table
}

func (g *AppGUI) applySystemProxy(host, port, proxyType string) error {
	err := g.sysProxyManager.SetProxy(host, port, proxyType)
	if err != nil {
		g.appendLog(common.LogLevelError, fmt.Sprintf("%s %s:%s (%s): %v\n", i18n.T("gui.log_apply_error"), host, port, proxyType, err))
		return err
	}

	g.switchProxy.SetChecked(true)
	g.activeProxyHost = host
	g.activeProxyPort = port
	g.appendLog(common.LogLevelInfo, fmt.Sprintf("%s: %s://%s:%s\n", i18n.T("gui.log_apply_success"), strings.ToLower(proxyType), host, port))
	g.highlightProxyInList(host, port)
	return nil
}

// sortProxyItems sorts the slice of UI wrappers based on the selected column index and direction.
func sortProxyItems(items []*ProxyItemWrapper, col int, asc bool) {
	sort.Slice(items, func(i, j int) bool {
		a, b := items[i], items[j]
		var less bool

		switch col {
		case 0:
			less = a.Source < b.Source
		case 1:
			less = a.Host < b.Host
		case 2:
			less = a.Port < b.Port
		case 3:
			less = string(a.Type) < string(b.Type)
		case 4:
			less = a.Country < b.Country
		case 5:
			less = a.TCPMs < b.TCPMs
		case 6:
			less = a.HTTPMs < b.HTTPMs
		default:
			less = false
		}

		if asc {
			return less
		}
		return !less
	})
}

// buildSortableHeader creates a table header with clickable columns for sorting.
// The sorting state (active column and direction) is managed locally via closures.
func (g *AppGUI) buildSortableHeader(hasButtonCol bool) (*fyne.Container, func(int, bool)) {
	baseTexts := []string{
		i18n.T("gui.header_source"),
		i18n.T("gui.header_host"),
		i18n.T("gui.header_port"),
		i18n.T("gui.header_type"),
		i18n.T("gui.header_country"),
		i18n.T("gui.header_tcp"),
		i18n.T("gui.header_http"),
	}

	buttons := make([]*widget.Button, len(baseTexts))
	stateCol := -1
	stateAsc := true

	updateLabels := func(activeCol int, asc bool) {
		for i, btn := range buttons {
			text := baseTexts[i]
			if i == activeCol {
				if asc {
					text += " ▲"
				} else {
					text += " ▼"
				}
			}
			btn.SetText(text)
		}
	}
	for idx, txt := range baseTexts {
		btn := widget.NewButton(txt, func() {
			if stateCol == idx {
				stateAsc = !stateAsc
			} else {
				stateCol = idx
				stateAsc = true
			}

			sortProxyItems(g.filteredProxyItems, idx, stateAsc)
			updateLabels(stateCol, stateAsc)

			if g.table != nil {
				g.table.Refresh()
			}
		})

		btn.Importance = widget.LowImportance
		btn.Alignment = widget.ButtonAlignLeading
		buttons[idx] = btn
	}

	headerObjects := make([]fyne.CanvasObject, len(buttons))
	for i, b := range buttons {
		headerObjects[i] = b
	}

	if hasButtonCol {
		headerObjects = append(headerObjects, widget.NewLabel(""))
	}

	return container.NewGridWithColumns(len(headerObjects), headerObjects...), updateLabels
}
