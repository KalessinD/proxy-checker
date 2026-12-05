# Proxy Checker Architecture

The application validates public proxy lists, shows the results in a table and can apply a working proxy to the OS settings. The diagram below shows the components and the direction of their dependencies. Dependencies point from the caller to the callee: the top layer knows the middle, the middle knows the ports, and adapters do not import the presentation layer. `common` and `config` are imported by almost every package, so only their main consumers are drawn.

```mermaid
flowchart TD
    Main["cmd/proxy-checker"]
    Builder["app - composition root"]
    CLI["cli - flags, fetch and check output"]
    GUI["gui - Fyne screens, results table, monitor controls"]
    Usecase["usecase - RunPipeline orchestration"]
    Services["services - checker, verifier, monitor"]
    Fetcher["fetcher - proxymania, thespeedx, proxifly, monosans"]
    Cache["cache - results and raw-list storage"]
    Proxies["proxies - proxy dial clients"]
    Sysproxy["sysproxy - OS proxy settings"]
    Common["common - domain types, i18n, GeoIP, logger"]
    Config["config - TOML settings"]

    subgraph Presentation
        GUI
        CLI
    end

    subgraph Core
        Usecase
        Services
    end

    subgraph Adapters
        Fetcher
        Cache
        Proxies
        Sysproxy
    end

    Main --> Builder
    Main --> CLI
    Builder --> GUI
    Builder --> Usecase
    Builder --> Sysproxy
    GUI --> Usecase
    GUI --> Cache
    GUI --> Services
    GUI --> Common
    CLI --> Usecase
    CLI --> Cache
    CLI --> Common
    Usecase --> Services
    Usecase --> Fetcher
    Usecase --> Cache
    Services --> Proxies
    Services --> Common
    Fetcher --> Common
    Cache --> Common
    Config --> Common
```

### Components

1. **cmd/proxy-checker:** The entry point. Loads the config, builds the concrete pipeline runner (`usecase.NewDefaultPipelineRunner(services.NewProxyChecker())`) and either hands control to the GUI builder or to the CLI, depending on the invocation.
2. **app:** The composition root for the GUI session. It wires the config, logger, pipeline runner, system proxy manager and cache storage into `gui.AppGUI` and shows the main window. The CLI session assembles its own dependencies in `cli.Run`.
3. **gui:** Fyne screens and widgets. It starts scans by calling the pipeline runner, maps the returned domain models into table rows, applies a selected proxy to the OS, runs the monitor switch from the controls bar, and renders the log panel. All widget mutations from background goroutines go through `fyne.Do`/`fyne.DoAndWait`. GUI code contains no worker pools; scans go through the pipeline, while the single-proxy screen calls the checker directly.
4. **cli:** Flag parsing and console output. Check mode runs the full pipeline through the usecase layer; fetch-only mode calls the fetchers directly to print raw per-source counts.
5. **usecase:** The pipeline use-case. `RunPipeline` fetches raw proxies from the configured sources (through the cache for raw lists), deduplicates them by host and port so each proxy is checked once, feeds them to the checker in batches, reports progress through callbacks and returns `[]*services.ProxyItemFull` sorted by latency. The first source in configuration order that supplied a proxy stays in its `Source` field; per-source fetch statistics stay raw while the total counts unique proxies. `PipelineRunner` is the port consumed by the GUI and CLI and implemented inside this package by the default runner; `ProxySource` and `ListCache` are satisfied by adapters. The checker is injected by the composition root.
6. **services:** The network layer. `ProxyChecker` validates one batch of raw items and produces `CheckResult` timings (TCP, HTTP, status code, protocol support); `ProxyVerifier` performs the per-proxy verification pass; the monitor probes the OS-level active proxy on a timer and switches to a batch-checked candidate on failure. This is the only package allowed to own goroutine pools, `WaitGroup`s and job channels.
7. **fetcher:** Source adapters. Each provider fetches and parses raw `ProxyItem`s (host, port, type, country, RTT) from its origin: proxymania (HTML pages with pagination), thespeedx and proxifly (plain text lists on GitHub), monosans (hourly re-checked JSON with ready-made country and timeout). Fetchers never validate proxies and never check network availability themselves.
8. **cache:** Persistence adapters. Two stores: validated results (keyed by source and type, with TTL) and raw fetched lists (to re-show the last scan without re-fetching). The stores satisfy ports owned by their consumers (`usecase.ListCache`, the GUI results storage interface) and log their own write failures instead of breaking a scan.
9. **proxies:** Low-level dialing over SOCKS4/SOCKS5/HTTP(S) proxies. It knows nothing about proxy lists; it opens one connection through one proxy.
10. **sysproxy:** Reads and writes the OS-level proxy settings (GNOME/gsettings on Linux, `networksetup` on macOS). Platform-specific files are separated by `GOOS` suffixes and build tags, with a no-op fallback for unsupported systems.
11. **common:** Domain vocabulary and cross-cutting helpers: `ProxyItem`, `Source`, `ProxyType`, the GeoIP resolver over `.mmdb` databases, the i18n loader (translations live in `common/i18n/*.json`), and the logger interface.
12. **config:** TOML configuration with CLI-flag overrides. Pure data, no behaviour beyond load/save.
13. **mocks:** gomock implementations generated from the port interfaces. Each `//go:generate mockgen` directive sits next to the interface it mocks (`mock_usecase.go`, `mock_checker.go`, `mock_verifier.go`, `mock_fetcher.go`, `mock_sys_proxy.go`, `mock_cache.go`).

### Layers and dependency rules

- **Dependency direction.** `gui`/`cli` → `usecase` → `services` → adapters (`fetcher`, `proxies`). No adapter imports `gui` or `cli`. Adapters do use domain types (`common`, `fetcher.ProxyItem`, `services.Result`), and `cache` additionally wraps `usecase.ErrListCacheMiss`, the sentinel error of the port it satisfies.
- **Interface responsibility (SRP).** `fetcher.Fetcher` only parses and fetches raw items; `services.CheckProxy`/`CheckBatch` only performs network validation and does not know where items came from; `common.GeoIPResolver` only maps an IP to a country name; the cache ports only persist. Mixing these responsibilities is prohibited — for example, adding an HTTP status check inside `Fetcher.Fetch` would be a rule violation.
- **Concurrency boundary.** Worker pools, `sync.WaitGroup`, job/result channels and per-proxy concurrency live in `services` only; the global worker cap (`common.MaxWorkers`, 512) is enforced when CLI flags are validated. GUI and CLI call `usecase.RunPipeline` (or the `PipelineRunner`) and receive a finished, latency-sorted slice. GUI may run business logic in a background goroutine, but every widget mutation from that goroutine must be wrapped in `fyne.Do`/`fyne.DoAndWait`.
- **Model mapping at the boundary.** Table rows are built from domain models by a plain mapping loop into `ProxyItemWrapper`; domain models are never stored as table data, although they do appear as parameters of apply and notification calls. Client-side table sorting happens in the GUI; the default latency sort happens in `services`.
- **Monitor integration.** The monitor worker lives in `services` and talks to the outside world only through ports: `MonitorNotifier` (log lines and desktop notifications) and the system proxy manager. The GUI provides the adapter implementations, so the worker stays UI-agnostic and testable.
- **Cancellation.** The caller's `context.Context` propagates everywhere: fetchers build requests with `NewRequestWithContext`, the checker honours it per dial (including SOCKS timeouts), and the monitor stops dispatching work as soon as the context is cancelled. One proxy failing must not abort the pipeline; a fetcher source failing or a broken GeoIP database is fatal for the run.
- **Platform code.** Platform-specific implementations live in files named `*_linux.go` / `*_darwin.go` with a matching `//go:build` tag in the file header; a `!linux && !darwin` fallback covers other systems. Tests mirror the build tags of the code they exercise.
