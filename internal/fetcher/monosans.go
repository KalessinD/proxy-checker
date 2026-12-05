package fetcher

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"proxy-checker/internal/common"
	"proxy-checker/internal/common/i18n"
	"strconv"
)

const (
	MonosansBaseURL        = "https://raw.githubusercontent.com/monosans/proxy-list/main/"
	monosansJSONFileName   = "proxies.json"
	monosansEmptyProxyType = common.ProxyType("")
)

// monosansProxy mirrors one entry of the monosans/proxy-list proxies.json.
// Only the fields consumed by the app are mapped; unknown fields are ignored.
type monosansProxy struct {
	Protocol    string               `json:"protocol"`
	Username    *string              `json:"username"`
	Password    *string              `json:"password"`
	Host        string               `json:"host"`
	Port        int                  `json:"port"`
	TimeoutSecs float64              `json:"timeout"`
	Geolocation *monosansGeolocation `json:"geolocation"`
}

// monosansGeolocation carries the ready-made geolocation of the exit IP.
type monosansGeolocation struct {
	Country *monosansCountry `json:"country"`
}

// monosansCountry is the country record inside the monosans geolocation.
type monosansCountry struct {
	ISOCode string            `json:"iso_code"`
	Names   map[string]string `json:"names"`
}

// MonosansFetcher fetches the hourly re-checked proxy list published as a
// plain JSON array in the monosans/proxy-list GitHub repository. Unlike the
// text providers it needs no GeoIP resolver: every entry already carries the
// country of the exit IP.
type MonosansFetcher struct {
	BaseURL string
	Logger  common.LoggerInterface
}

func NewMonosansFetcher(logger common.LoggerInterface) *MonosansFetcher {
	return &MonosansFetcher{
		BaseURL: MonosansBaseURL,
		Logger:  logger,
	}
}

func (f *MonosansFetcher) Fetch(ctx context.Context, settings Settings) ([]*ProxyItem, error) {
	entries, err := f.fetchJSON(ctx)
	if err != nil {
		return nil, err
	}
	return f.convertEntries(entries, settings), nil
}

func (f *MonosansFetcher) fetchJSON(ctx context.Context) ([]monosansProxy, error) {
	targetURL := f.BaseURL + monosansJSONFileName

	client := &http.Client{Timeout: fetcherClientTimeout}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return nil, fmt.Errorf("build request %s: %w", targetURL, err)
	}

	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetch %s: %w", targetURL, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("fetch %s: status %d", targetURL, resp.StatusCode)
	}

	var entries []monosansProxy
	if err := json.NewDecoder(resp.Body).Decode(&entries); err != nil {
		return nil, fmt.Errorf("parse %s: %w", targetURL, err)
	}

	return entries, nil
}

// convertEntries maps the parsed upstream entries onto raw proxy items,
// dropping the entries the pipeline cannot use and reporting one summary
// line per fetch instead of a warning per dropped entry.
func (f *MonosansFetcher) convertEntries(entries []monosansProxy, settings Settings) []*ProxyItem {
	items := make([]*ProxyItem, 0, len(entries))
	skippedUnsupported := 0
	skippedAuthenticated := 0
	skippedInvalid := 0

	for _, entry := range entries {
		proxyType, known := monosansProtocolType(entry.Protocol)
		if !known {
			skippedUnsupported++
			continue
		}

		if !matchesRequestedType(proxyType, settings.Type) {
			continue
		}

		// ProxyItem carries no credentials, so authenticated entries cannot be
		// used by the pipeline and are dropped here.
		if entry.Username != nil || entry.Password != nil {
			skippedAuthenticated++
			continue
		}

		if entry.Host == "" || entry.Port <= 0 || entry.Port > 65535 {
			skippedInvalid++
			continue
		}

		items = append(items, &ProxyItem{
			Host:    entry.Host,
			Port:    strconv.Itoa(entry.Port),
			Type:    proxyType,
			Country: monosansCountryName(entry.Geolocation, settings.Lang),
			RTT:     monosansRTTText(entry.TimeoutSecs),
			RTTms:   monosansRTTMs(entry.TimeoutSecs),
		})
	}

	if skippedUnsupported > 0 || skippedAuthenticated > 0 || skippedInvalid > 0 {
		f.Logger.Warnf(
			"skipped monosans entries: unsupported protocol %d, authenticated %d, invalid address %d",
			skippedUnsupported, skippedAuthenticated, skippedInvalid,
		)
	}

	return items
}

// monosansProtocolType maps a monosans protocol label to the internal proxy
// type and reports whether the app can check that type at all.
func monosansProtocolType(protocol string) (common.ProxyType, bool) {
	proxyType := common.ProxyType(protocol)
	if proxyType == common.ProxyAll || !common.IsKnownProxyType(proxyType) {
		return monosansEmptyProxyType, false
	}
	return proxyType, true
}

// matchesRequestedType reports whether an entry of the given type passes the
// requested type filter. The source publishes no separate https list, so http
// entries are offered for the https filter and the checker reports the actual
// TLS support per proxy.
func matchesRequestedType(entryType, requestedType common.ProxyType) bool {
	switch requestedType {
	case common.ProxyAll:
		return true
	case common.ProxyHTTPS:
		return entryType == common.ProxyHTTP || entryType == common.ProxyHTTPS
	case common.ProxyHTTP:
		return entryType == common.ProxyHTTP
	case common.ProxySOCKS4:
		return entryType == common.ProxySOCKS4
	case common.ProxySOCKS5:
		return entryType == common.ProxySOCKS5
	}
	return false
}

// monosansCountryName resolves the country label in the requested language,
// falling back to the default language, then the ISO code, then "N/A" —
// the same order the MaxMind resolver falls through.
func monosansCountryName(geolocation *monosansGeolocation, lang string) string {
	if geolocation == nil || geolocation.Country == nil {
		return i18n.T("common.na")
	}

	country := geolocation.Country

	if name, ok := country.Names[lang]; ok && name != "" {
		return name
	}

	if name, ok := country.Names[common.DefaultLanguage]; ok && name != "" {
		return name
	}

	if country.ISOCode != "" {
		return country.ISOCode
	}

	return i18n.T("common.na")
}

func monosansRTTMs(timeoutSecs float64) int {
	if timeoutSecs <= 0 {
		return DefaultUnknownRTT
	}
	return int(math.Round(timeoutSecs * 1000))
}

func monosansRTTText(timeoutSecs float64) string {
	if timeoutSecs <= 0 {
		return i18n.T("common.na")
	}
	return strconv.Itoa(monosansRTTMs(timeoutSecs)) + " ms"
}
