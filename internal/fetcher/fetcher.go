package fetcher

import (
	"context"
	"proxy-checker/internal/common"
	"time"
)

//go:generate mockgen -destination=../../internal/mocks/mock_fetcher.go -package=mocks proxy-checker/internal/fetcher Fetcher

type (
	ProxyItem struct {
		Host    string           `json:"host"`
		Port    string           `json:"port"`
		Country string           `json:"country"`
		Type    common.ProxyType `json:"type"`
		RTT     string           `json:"rtt"`
		RTTms   int              `json:"rtt_ms"`
		Source  common.Source    `json:"source"`
	}

	Settings struct {
		Type     common.ProxyType
		MaxRTT   int
		Pages    int
		Timeout  int
		Resolver common.GeoIPResolver
		Lang     string
	}

	Fetcher interface {
		Fetch(ctx context.Context, settings Settings) ([]*ProxyItem, error)
	}
)

const (
	fetcherClientTimeout = 20 * time.Second

	// DefaultUnknownRTT marks a proxy whose response time the source did not
	// report. It sorts as the slowest entry and never passes the RTT filter.
	DefaultUnknownRTT = 99999
)

func NewFetcher(source common.Source, logger common.LoggerInterface) Fetcher {
	switch source {
	case common.SourceProxifly:
		return NewTextListFetcher(ProxiFlyURL, NewProxiflyProvider(), logger)
	case common.SourceMonosans:
		return NewMonosansFetcher(logger)
	case common.SourceTheSpeedX:
		return NewTextListFetcher(TheSpeedXBaseURL, NewTheSpeedXProvider(), logger)
	case common.SourceProxyMania:
		return NewProxyManiaFetcher(logger)
	default:
		return NewProxyManiaFetcher(logger)
	}
}
