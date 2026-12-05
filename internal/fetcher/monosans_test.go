package fetcher_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"proxy-checker/internal/common"
	"proxy-checker/internal/common/i18n"
	"proxy-checker/internal/fetcher"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

// monosansFixture mirrors the real proxies.json structure with the fields
// the fetcher consumes, plus entries that must be skipped, filtered out or
// resolved through the country fallbacks.
const monosansFixture = `[
  {
    "protocol": "http",
    "username": null,
    "password": null,
    "host": "1.1.1.1",
    "port": 8080,
    "timeout": 0.18,
    "geolocation": {"country": {"iso_code": "US", "names": {"en": "United States"}}}
  },
  {
    "protocol": "socks5",
    "username": null,
    "password": null,
    "host": "2.2.2.2",
    "port": 1080,
    "timeout": 0.0,
    "geolocation": {"country": {"iso_code": "DE", "names": {"en": "Germany"}}}
  },
  {
    "protocol": "socks4",
    "username": null,
    "password": null,
    "host": "3.3.3.3",
    "port": 4153,
    "timeout": 6.085,
    "geolocation": {"country": {"iso_code": "RU", "names": {"en": "Russia"}}}
  },
  {
    "protocol": "http",
    "username": "user",
    "password": "pass",
    "host": "4.4.4.4",
    "port": 3128,
    "timeout": 0.5,
    "geolocation": {"country": {"iso_code": "FR", "names": {"en": "France"}}}
  },
  {
    "protocol": "utp",
    "username": null,
    "password": null,
    "host": "5.5.5.5",
    "port": 7777,
    "timeout": 0.5,
    "geolocation": null
  },
  {
    "protocol": "http",
    "username": null,
    "password": null,
    "host": "6.6.6.6",
    "port": 80,
    "timeout": 1.0,
    "geolocation": {"country": {"iso_code": "", "names": {}}}
  },
  {
    "protocol": "http",
    "username": null,
    "password": null,
    "host": "7.7.7.7",
    "port": 8080,
    "timeout": 0.5,
    "geolocation": null
  },
  {
    "protocol": "http",
    "username": null,
    "password": null,
    "host": "8.8.8.8",
    "port": 3128,
    "timeout": 1.0,
    "geolocation": {"country": {"iso_code": "NL", "names": {}}}
  },
  {
    "protocol": "http",
    "username": null,
    "password": null,
    "host": "",
    "port": 0,
    "timeout": 0.5,
    "geolocation": null
  },
  {
    "protocol": "https",
    "username": null,
    "password": null,
    "host": "9.9.9.9",
    "port": 443,
    "timeout": 0.9,
    "geolocation": {"country": {"iso_code": "JP", "names": {"en": "Japan"}}}
  }
]`

// recordingLogger captures warnings so tests can assert on the summary line
// without a zap observer.
type recordingLogger struct {
	warnings []string
}

func (l *recordingLogger) Info(_ ...any)             {}
func (l *recordingLogger) Error(_ ...any)            {}
func (l *recordingLogger) Warn(_ ...any)             {}
func (l *recordingLogger) Debug(_ ...any)            {}
func (l *recordingLogger) Infof(_ string, _ ...any)  {}
func (l *recordingLogger) Errorf(_ string, _ ...any) {}
func (l *recordingLogger) Debugf(_ string, _ ...any) {}

func (l *recordingLogger) Warnf(msg string, fields ...any) {
	l.warnings = append(l.warnings, fmt.Sprintf(msg, fields...))
}

func (l *recordingLogger) Sync() error { return nil }

func newMonosansTestFetcher(t *testing.T, responseBody string, statusCode int) *fetcher.MonosansFetcher {
	t.Helper()

	return newMonosansTestFetcherWithLogger(t, responseBody, statusCode, common.NewZapLogger(zap.NewNop().Sugar()))
}

func newMonosansTestFetcherWithLogger(
	t *testing.T,
	responseBody string,
	statusCode int,
	logger common.LoggerInterface,
) *fetcher.MonosansFetcher {
	t.Helper()

	testServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(statusCode)
		_, _ = w.Write([]byte(responseBody))
	}))
	t.Cleanup(testServer.Close)

	monosansFetcher := fetcher.NewMonosansFetcher(logger)
	monosansFetcher.BaseURL = testServer.URL + "/"
	return monosansFetcher
}

func TestMonosansFetcher_Fetch_Success(t *testing.T) {
	err := i18n.Init("en")
	if err != nil {
		t.Fatal(err)
	}

	fetcherInstance := newMonosansTestFetcher(t, monosansFixture, http.StatusOK)

	// The "all" type must return every entry that has a supported protocol,
	// no credentials and a usable address: seven valid proxies out of the
	// ten fixture entries.
	items, err := fetcherInstance.Fetch(t.Context(), fetcher.Settings{Type: common.ProxyAll, Lang: "en"})
	require.NoError(t, err)

	require.Len(t, items, 7)

	assert.Equal(t, "1.1.1.1", items[0].Host)
	assert.Equal(t, "8080", items[0].Port)
	assert.Equal(t, common.ProxyHTTP, items[0].Type)
	assert.Equal(t, "United States", items[0].Country)
	assert.Equal(t, "180 ms", items[0].RTT)
	assert.Equal(t, 180, items[0].RTTms)

	assert.Equal(t, "2.2.2.2", items[1].Host)
	assert.Equal(t, common.ProxySOCKS5, items[1].Type)
	assert.Equal(t, fetcher.DefaultUnknownRTT, items[1].RTTms, "zero timeout must map to the unknown RTT")
	assert.Equal(t, "N/A", items[1].RTT, "zero timeout must not produce a numeric RTT label")

	assert.Equal(t, "3.3.3.3", items[2].Host)
	assert.Equal(t, common.ProxySOCKS4, items[2].Type)
	assert.Equal(t, "6085 ms", items[2].RTT)
	assert.Equal(t, 6085, items[2].RTTms)

	// An entry whose country record is empty must fall back to the "N/A" label.
	assert.Equal(t, "6.6.6.6", items[3].Host)
	assert.Equal(t, "N/A", items[3].Country)

	// An entry without any geolocation must also fall back to "N/A".
	assert.Equal(t, "7.7.7.7", items[4].Host)
	assert.Equal(t, "N/A", items[4].Country)

	// When the localized name is missing, the ISO code must be used.
	assert.Equal(t, "8.8.8.8", items[5].Host)
	assert.Equal(t, "NL", items[5].Country)

	// An https entry is kept as-is when the upstream list ever ships one.
	assert.Equal(t, "9.9.9.9", items[6].Host)
	assert.Equal(t, common.ProxyHTTPS, items[6].Type)
	assert.Equal(t, "Japan", items[6].Country)
}

func TestMonosansFetcher_Fetch_SkipsReportedInOneWarning(t *testing.T) {
	logger := &recordingLogger{}
	fetcherInstance := newMonosansTestFetcherWithLogger(t, monosansFixture, http.StatusOK, logger)

	items, err := fetcherInstance.Fetch(t.Context(), fetcher.Settings{Type: common.ProxyAll, Lang: "en"})
	require.NoError(t, err)
	require.Len(t, items, 7)

	// The unsupported protocol, the authenticated entry and the invalid
	// address are dropped, but reported once per fetch instead of once per
	// dropped entry.
	require.Len(t, logger.warnings, 1)
	warning := logger.warnings[0]
	assert.Contains(t, warning, "unsupported protocol 1")
	assert.Contains(t, warning, "authenticated 1")
	assert.Contains(t, warning, "invalid address 1")
}

func TestMonosansFetcher_Fetch_TypeFilters(t *testing.T) {
	err := i18n.Init("en")
	if err != nil {
		t.Fatal(err)
	}

	fetcherInstance := newMonosansTestFetcher(t, monosansFixture, http.StatusOK)

	t.Run("HTTP filter returns only http protocol entries", func(t *testing.T) {
		items, err := fetcherInstance.Fetch(t.Context(), fetcher.Settings{Type: common.ProxyHTTP, Lang: "en"})
		require.NoError(t, err)
		require.Len(t, items, 4)
		assert.Equal(t, common.ProxyHTTP, items[0].Type)
		assert.Equal(t, common.ProxyHTTP, items[3].Type)
	})

	t.Run("SOCKS4 filter returns only socks4 entries", func(t *testing.T) {
		items, err := fetcherInstance.Fetch(t.Context(), fetcher.Settings{Type: common.ProxySOCKS4, Lang: "en"})
		require.NoError(t, err)
		require.Len(t, items, 1)
		assert.Equal(t, "3.3.3.3", items[0].Host)
	})

	// The source has no separate https list: the HTTPS filter must fall back
	// to the http protocol entries so the checker can validate them in HTTPS
	// mode. Entries that already carry the https label are kept as well.
	t.Run("HTTPS filter falls back to http entries", func(t *testing.T) {
		items, err := fetcherInstance.Fetch(t.Context(), fetcher.Settings{Type: common.ProxyHTTPS, Lang: "en"})
		require.NoError(t, err)
		require.Len(t, items, 5)
		for _, item := range items {
			assert.NotEqual(t, common.ProxySOCKS4, item.Type, "socks entries must not leak into the https filter")
			assert.NotEqual(t, common.ProxySOCKS5, item.Type, "socks entries must not leak into the https filter")
		}
	})
}

func TestMonosansFetcher_Fetch_CountryLanguageFallback(t *testing.T) {
	err := i18n.Init("en")
	if err != nil {
		t.Fatal(err)
	}

	fetcherInstance := newMonosansTestFetcher(t, monosansFixture, http.StatusOK)

	// Upstream ships country names in English only: with a Russian UI the
	// fetcher must fall back to the default-language name instead of
	// returning the "N/A" label for a proxy that has a known country.
	items, err := fetcherInstance.Fetch(t.Context(), fetcher.Settings{Type: common.ProxyAll, Lang: "ru"})
	require.NoError(t, err)
	require.NotEmpty(t, items)
	assert.Equal(t, "United States", items[0].Country)
}

func TestMonosansFetcher_Fetch_HttpError(t *testing.T) {
	fetcherInstance := newMonosansTestFetcher(t, "forbidden", http.StatusForbidden)

	items, err := fetcherInstance.Fetch(t.Context(), fetcher.Settings{Type: common.ProxyAll})

	require.Error(t, err)
	assert.Nil(t, items)
	assert.Contains(t, err.Error(), "status 403")
}

func TestMonosansFetcher_Fetch_BrokenJSON(t *testing.T) {
	fetcherInstance := newMonosansTestFetcher(t, "{not a json array", http.StatusOK)

	items, err := fetcherInstance.Fetch(t.Context(), fetcher.Settings{Type: common.ProxyAll})

	require.Error(t, err)
	assert.Nil(t, items)
	assert.Contains(t, err.Error(), "parse")
}

func TestMonosansFetcher_Fetch_CanceledContext(t *testing.T) {
	fetcherInstance := newMonosansTestFetcher(t, monosansFixture, http.StatusOK)

	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	items, err := fetcherInstance.Fetch(ctx, fetcher.Settings{Type: common.ProxyAll})

	require.Error(t, err)
	require.ErrorIs(t, err, context.Canceled, "the wrapped request error must unwrap to context.Canceled")
	assert.Nil(t, items)
}
