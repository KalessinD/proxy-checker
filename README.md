# Proxy Checker

A fast, concurrent proxy parser and checker with a native cross-platform GUI and a powerful CLI. Written in Go.

## Badges

[![Coverage](https://img.shields.io/codecov/c/github/KalessinD/proxy-checker?style=flat-square)](https://codecov.io/gh/KalessinD/proxy-checker)

## Features

- **Multi-protocol Support:** Check HTTP, HTTPS, SOCK4, and SOCK5 proxies.
- **Dual Interface:** 
  - **Native GUI:** Built with [Fyne v2](https://fyne.io/). Features an adaptive, scalable data table, real-time logs, and progress tracking.
   - **CLI:** Perfect for automation, scripting, and integration with other tools.
- **Interactive Filtering:** Filter results in the GUI table by source and country without re-running checks.
- **Cross-platform:** Linux and macOS. On macOS support is currently in alpha: direct integration with the system proxy through `networksetup` on every network service, release artifacts for arm64 and amd64.
- **Multiple Parsing Sources:** 
  - `proxymania.su`: Parses interactive pages with filtering by response time (RTT) and protocol. Supports pagination. Heads-up: the site is present in the Russian ISP/RKN block registries — from a blocked network the fetcher receives the provider's stub page (with a self-signed TLS certificate) and yields zero proxies.
  - `thespeedx`: Fetches raw lists directly from GitHub repositories.
  - `proxifly`: Fetches raw lists directly from GitHub repositories.
  - `monosans`: Fetches the hourly re-checked `proxies.json` from the monosans/proxy-list GitHub repository. No signup and no API key; every entry already carries the country of the exit IP (no GeoIP lookup needed) and the measured response time, which is shown in the fetch-only CLI output. The pipeline still measures the real latency of every proxy during validation. The source publishes no separate HTTPS list — for the HTTPS filter the HTTP entries are fetched and validated in HTTPS mode, so only proxies that accept a TLS connection pass; such rows keep the `http` type label, because the label reflects the raw list rather than the validated protocol.
- **High Performance:** 
  - Highly concurrent checking using worker pools.
  - Strict `context.Context` timeout management (prevents goroutine leaks on cancellation, even with SOCK5).
- **System Integration (Linux/GNOME):** One-click application of a working proxy to the OS system settings directly from the GUI.
- **Flexible Targeting:** Test proxies against predefined targets (Google, YouTube, ChatGPT, Telegram) or any custom URL.
- **Clean Architecture:** Strict separation of concerns (`CLI`, `GUI`, `Services`, `Fetchers`, `Config`). Strongly typed domain models.

## Screenshots

![The main screen while scanning](docs/images/checker-in-scan-process.png)

![The main screen after scan process is finished](docs/images/checker-scan-is-finished.png)

## Installation & Building

### Prerequisites
- Go 1.26 or higher
- Make (optional, for using the Makefile)
- C compiler (GCC/Clang) and development libraries (required by Fyne for GUI compilation)

On Linux (Debian/Ubuntu), the GUI build needs the following packages (the CI pipeline installs the same set, see `.github/workflows/pipeline.yml`). Run `make install-deps` to check them and install the missing ones (it asks for confirmation and runs `sudo apt-get`, so the sudo password is entered interactively), or install manually:

```bash
sudo apt-get install -y gcc pkg-config libgl1-mesa-dev xorg-dev libasound2-dev \
  libfreetype6-dev libfontconfig1-dev libwayland-dev libxkbcommon-dev
```

`libwayland-dev` and `libxkbcommon-dev` are required since Fyne 2.8: the bundled glfw 3.4 compiles the Wayland backend by default. If Wayland headers are not an option, the GUI can be built with the X11 backend instead: `GOFLAGS="-tags=x11" make build` (X11 headers only, the app then runs via XWayland on Wayland desktops).

### Build from source

Clone the repository and build the binary:

```bash
git clone https://github.com/KalessinD/proxy-checker.git
cd proxy-checker
```

### Build the binary to ./bin/proxy-checker
```bash
make build
```

### Run the binary as ./bin/proxy-checker
```bash
make run
```

### Install (Linux)

To install the binary system-wide (`/usr/bin/`), copy the application icon, and create a desktop shortcut:

```bash
sudo make install
```
*(Note: Ensure your `assets/proxy-checker.png` exists before running install).*

### Install (macOS)

To install the binary system-wide (`/usr/local/bin`):

```bash
make build
sudo make install
```

Alternatively, download the ready-to-run universal `proxy-checker-macos` binary (arm64 + amd64) from the [releases page](https://github.com/KalessinD/proxy-checker/releases) and put the binary wherever you prefer.

## Usage

### GUI Mode

Simply run the executable. By default, it launches the graphical interface.

```bash
# CLI
./bin/proxy-checker -proxies-stat -lang en -check -rtt 150 -source proxymania -dest some-host.com -type socks5

# GUI
./bin/proxy-checker -gui
```

**GUI Workflow:**
1. Open **Settings** (top-right menu) to configure the proxy source, type, timeouts, threads, and target website.
2. Click **"Проверить по источнику*" (Check by source) to fetch and validate proxies.
3. View real-time logs and progress.
4. Once finished, use the **Apply** button in the table to set the selected proxy as your system proxy (GNOME-based desktops).

### CLI Mode

The CLI is designed for quick checks and pipeline scripting.

**Check a single proxy:**
```bash
./bin/proxy-checker -proxy "1.2.3.4:1080" -type socks5 -dest "https://google.com"
```

**Fetch a list of proxies (without checking):**
```bash
./bin/proxy-checker -proxies-stat -source proxymania -type socks5 -rtt 100 -pages 2
```

**Fetch and check proxies concurrently:**
```bash
./bin/proxy-checker -proxies-stat -source thespeedx -type socks5 -check -workers 128 -timeout 10s
```

### CLI Flags

| Flag | Description | Default |
| :-- | :-- | :-- |
| `-gui` | Run in graphical interface mode | `false` |
| `-proxy` | Address of a single proxy to check (`host:port`) | - |
| `-dest` | Target URL to check the proxy against | `google.com` |
| `-type` | Proxy type (`http`, `https`, `socks4`, `socks5`, `all`) | `socks5` |
| `-proxies-stat` | Enable mode to fetch proxy lists | `false` |
| `-check` | Must be used with `-proxies-stat`. Performs actual validation | `false` |
| `-source` | Source for fetching (`proxymania`, `thespeedx`, `proxifly`, `monosans`) | `proxymania` |
| `-rtt` | Max response time in ms for `proxymania` source | `150` |
| `-pages` | Number of pages to parse from `proxymania` | `4` |
| `-geoip-db` | Path to GeoIP database file (.mmdb) | - |
| `-http2` | Check HTTP/2 support (recommended only for https/socks5) | `false` |
| `-lang` | Interface language (`ru`, `en`) | `en` |
| `-log` | Path to the log file | `/tmp/proxy-checker.log` |
| `-workers` | Number of concurrent checking threads | `256` |
| `-timeout` | Timeout for a single proxy check | `10s` |

## Configuration

Proxy Checker uses a TOML settings file located at `~/.config/proxy-checker.conf`.

If the file does not exist, it is automatically created with default values on the first run.

**Example `proxy-checker.conf`:**
```toml
type = "socks5"
timeout = "3s"
dial_timeout = "30s"
workers = 512
dest_addr = "youtube.com"
source = "proxymania"
rtt = 150
pages = 5
theme = "light"
min_height = 480
min_width = 640
check_http2 = false
log_path = "/tmp/proxy-checker.log"
cache_ttl = 3600
lang = "en"
```
*Note: CLI flags override the values defined in the configuration file.*

### Raw List Cache

Raw proxy lists fetched from sources are cached separately from the check results: one plain text file per `source:type` in the system temporary directory (`proxy-checker-lists/`). Within the fixed 4-hour TTL, a scan reuses the cached list instead of hitting the source; an expired or missing list triggers a regular fetch and refreshes the cache. This also keeps scans working when a source is temporarily unreachable. The TTL is not configurable; delete the directory to force a re-fetch. Empty lists are never cached and an empty cached list is treated as a miss, so a blocked source (e.g. an ISP/RKN stub page) cannot pin zero proxies for the whole TTL.

### GeoIP Database Setup
By default, the app displays `N/A` for the country if the proxy source does not provide it (e.g., `thespeedx`). To resolve countries automatically by P, you need a local `.mmdb` database file.

The application supports the standard MaxMind DB format. You can use either of the following free databases (both are fully compatible):
*   **MaxMind GeoLite2** (Free, requires [registration](https://dev.maxmind.com/geoip/geolite2-free-geolocation-data))
*   **DB-IP Lite** (Free, requires [registration](https://db-ip.com/db/lite.php))

You can provide the database in the following ways:

1.  **At runtime (External file):**
    Specify the path to the `.mmdb` file via:
    *   The GUI settings screen.
    *   The `geoip_db_path` parameter in `~/.config/proxy-checker.conf`.
    *   The `-geoip-db` CLI flag.

*Note: If you load the database via settings or CLI, it is applied immediately without restarting the application.*

If no database is provided, the GUI will display a persistent informational warning at the top of the main screen, reminding you that GeoIP is not connected.

## Project Structure

The project follows standard Go layout principles with clean separation between interfaces and business logic:

```text
.
... cmd/proxy-checker/   # Application entry point
... internal/
    - cache/
    - cli/              # Command line interface and argument parsing
    - common/           # Shared domain types (ProxyType, Source)
    - fetcher/          # Web scrapers for different proxy sources
    - config/           # TOML settings loading, saving, and validation
    - gui/              # Fyne v2 graphical interface (windows, widgets)
    - proxies/          # Low-level proxy dialers (SOCK4/5, HTTP)
    - services/         # Core business logic (checking, fetching pipeline)
    - sysproxy          # classes to work with system proxy settings
... assets/             # Icons and static resources
... Makefile
```

## Contributing

Pull requests are welcome. For major changes, please open an issue first to discuss what you would like to change.

## License

[MIT](LICENSE)
