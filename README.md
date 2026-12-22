# 🚀 SmartProxy

**SmartProxy** is a cross-platform network utility (macOS + Windows) designed to solve the complexity of managing multiple network environments simultaneously. It acts as an intelligent router that sits between your applications and your various network interfaces (Company VPN, Personal VPN/GFW, and Direct/Local), allowing seamless access to all resources without manual switching.

## 🌟 Key Features

*   **Intelligent Routing**: Automatically routes traffic based on domain rules.
    *   **Company Domains**: Routes specified corporate domains through your Company VPN interface.
    *   **GFW List**: Automatically routes blocked domains (via `gfwlist.txt` + custom rules) through your Personal VPN interface.
    *   **Direct/Bypass**: Keeps local and regular traffic on your default interface for maximum speed.
*   **Modern Web GUI**: A clean, responsive Bootstrap-based control panel to manage settings and view real-time logs.
*   **System Tray Integration**:
    *   Quick "Start/Stop" controls from the system tray.
    *   One-click access to the configuration page.
    *   Visual status indicator (🚀).
*   **Zero-Conflict Architecture**:
    *   Uses a **random available port** for the GUI to prevent "Address already in use" errors.
    *   **Single Instance Lock** ensures you don't accidentally run multiple copies.
*   **Developer Friendly**:
    *   Real-time connection logging for debugging network paths.
    *   JSON-based configuration for easy backup/restore.
    *   One-click build script (`build.sh`) included.

### Connection monitor on macOS and Windows

Open **Connections** in the local console to inspect established IPv4 TCP
sockets. Search by application, PID, endpoint, adapter or routing rule.
Expand a row to compare the application's socket with the proxy's outbound
socket. **Pause** freezes the list and **Refresh** takes a single snapshot.
While visible, the panel waits one second after each snapshot before polling
again. Switching tabs or hiding the page stops polling.

Sort by upload speed, download speed, bytes sent or bytes received. **Active only**
shows sockets with traffic since the previous sample. Rates use elapsed time
between samples. A dash indicates missing data or a first sample. Proxy counters
track forwarded bytes for the life of each session. On macOS, other sockets
use per-connection byte counts from `nettop` when available. On Windows,
SmartProxy reads existing TCP EStats counters for other applications. When
running as administrator, it enables missing data counters on established
IPv4 connections as the panel samples them. SmartProxy never prompts for
elevation or disables shared counters. Collection can remain enabled until
the connection closes. Totals may omit traffic sent before collection began.
Windows uses TCP EStats **ThruBytesAcked** for uploads and **ThruBytesReceived**
for downloads. Acknowledgements can lag behind writes. Raw DataBytesOut can
count retransmissions. Proxy counters include forwarded HTTP headers or TLS
records and exclude the proxy negotiation. For local pairs, the Windows
monitor uses listener ownership to prefer the connecting side in totals.

With standard privileges, Windows sockets without readable counters show
a dash and a permission notice. SmartProxy session counters remain available
regardless of elevation.

The two totals cover sampled established IPv4 connections before filters.
A proxy session counts once, excluding its local peer and outbound socket.
Local console traffic and duplicate socket pairs are excluded. Connections
that open and close between samples do not contribute to the displayed rates.

**Via SmartProxy** matches client sockets against active tunnels in this
instance. The target comes from the proxy request and the rule is recorded
at dial time. Other sockets include local peers, outbound proxy sockets and
applications using other proxies. The adapter is inferred from the source IP,
so a VPN redirect can appear as loopback. Short connections may be missed.
The monitor does not inspect packets, resolve IPs to names, install drivers,
change routes or persist snapshots.

The native macOS build uses libproc to read sockets visible to the current
user. Protected processes and processes owned by other users may be absent.
A missing process name appears as **Unknown**. No elevated privileges are required.

### Network Quality

Open **Network Quality** to compare recent SOCKS5, HTTP and fixed-interface
HTTP connections. The view uses the last 30 minutes of the most recent
2,048 dial outcomes across all destinations. Each incoming proxy request
counts once even if the dialer retries several resolved IPs. Filter by
route or search for a host, port, source IP, proxy entry or rule. Expand a
group for failure stages, timing and transfer details.

* Success means that the outbound connection or upstream tunnel was ready.
  Client TLS, HTTP response status and page load times are outside this metric.
* Mean, median and nearest-rank P95 describe successful setup times. Lookup
  time includes DNS cache hits. TCP dial time sums attempts, including any
  system resolution needed to reach an upstream proxy. A dash means no sample.
* Route is the selected interface or policy. System and upstream traffic is
  not attributed to a physical adapter. The last successful source IP is
  displayed separately. Timeouts are included in failures.
* Transfer totals are posted when a session closes. Combined rate divides
  bytes forwarded in both directions by summed session durations, including
  idle time. This is not a link capacity test.
* Samples contain host and port, never request paths or payloads. The bounded
  in-memory buffer is cleared by **Clear all** or process exit. **Pause**
  stops refreshing the display only. No active probing or route changes occur.

### Route history

Open **Network Quality → Route history** to see longer-term observations.
The default selection follows the current network. Choose another saved
network to inspect it separately. Groups are keyed by network fingerprint,
host and port, proxy entry, rule and selected route. An attempt within the
last 24 hours makes a group recent. Means include all retained successful
setups, even when the last attempt failed. Suggestions are read-only unless you explicitly choose an alternative
interface in **Network & DNS → Automatic routing alternative**. None (the
default) keeps automatic routing disabled. This option permits both DNS and
TCP on the alternative for Default domains over HTTP 17890 and SOCKS5.
Company domains, bypass rules, GFW, literal IPs and fixed HTTP are excluded.
No background probes run. A failed dial can try the other interface once
before any payload is forwarded. Each dial is recorded separately. A clear
recent advantage can put the alternative first on new connections. A failure
on that interface in the current hour suppresses preference for that hour.
Changing networks or clearing history invalidates the decision. System DNS
and private IPs still follow the system route.

* **Active interfaces** estimates the type of each active IPv4 adapter from
  its name and, on Windows, its type and description. Windows also groups
  established public IPv4 TCP connections of recognized tunnel processes
  by peer and source interface. A tunnel process using a VPN interface
  suggests possible nesting. It does not identify the tunnel carrying any
  single request. These live observations are not added to the history file.
* **Route suggestions** compares active, non-virtual interface candidates
  in the current environment for the same host, port, entry and rule.
  Only Default and GFW routes via HTTP or SOCKS5 qualify. The analysis
  uses hourly buckets starting within the last 24 hours and needs at
  least five attempts per candidate. The leading success rate must be
  at least 90%. When alternatives are within 10 percentage points, the
  leader must also have at least 20% and 10 ms faster mean successful
  setup than those alternatives. Setup excludes TLS and server response
  time. Fixed, system, upstream and company routes are excluded.

* Network identification uses the active IPv4 interfaces, addresses, gateway
  and resolver information, plus configured proxy and DNS settings. Only a
  digest identifies the environment. A DHCP change can create a new group,
  and two networks with identical visible attributes can share one.
  Interface notifications trigger a refresh, with a one-minute periodic
  check. Learning pauses while the environment is unknown.
* Local **route-history.json** in the SmartProxy user directory stores
  plaintext destination names and ports, route labels, hourly counts,
  timing totals and last-attempt times. A custom config uses
  `<config path>.route-history.json`. Keep this file private. No payloads,
  URL paths, source IPs or raw error messages are saved in this file.
* Changed data is written every 30 seconds and at normal exit. An abrupt
  exit can lose the last batch. The oldest hourly buckets are removed
  after at most seven days or when the 4,096-bucket limit is reached.
  An unreadable file is left intact, with a warning in the history view.
  **Clear history** deletes the saved file and all networks' hourly
  records. New traffic starts learning again. Live samples are independent.

## 🛠 Installation & Build

### Prerequisites
*   Go 1.25.6+
*   macOS (for `.app` bundle) or Windows (for `.exe`)

### Building from Source

1.  Clone the repository:
    ```bash
    git clone https://github.com/MarioStudio/SmartProxy.git
    cd SmartProxy
    ```

2.  Build the macOS application bundle:
    ```bash
    ./build.sh
    ```
    This will create/update `SmartProxy.app` in the current directory.

### Build for Windows

Use one of the following methods:

1.  Via script (recommended):
    ```bash
    ./build-windows.sh
    ```

    This script automatically installs `github.com/akavel/rsrc`, embeds `assets/tray.ico` into a temporary `SmartProxy.syso`, and then builds the Windows GUI binary with that icon.

2.  Or direct Go command (manual icon embedding):
    ```bash
    go install github.com/akavel/rsrc@v0.10.2
    rsrc -ico assets/tray.ico -o SmartProxy.syso
    GOOS=windows GOARCH=amd64 go build -ldflags="-H=windowsgui" -o SmartProxy.exe .
    rm -f SmartProxy.syso
    ```

This will generate `SmartProxy.exe` (no console window) with the same core proxy + tray + web control panel workflow, and includes the tray icon from `assets/tray.ico`.

### Build All Targets

Use one command to build all available targets:

```bash
./build-all.sh
```

Output behavior:
*   Always builds:
    *   `SmartProxy.exe` (Windows GUI, no console)
*   Builds `SmartProxy.app` only when running on a macOS host; on Linux/Windows hosts it is skipped with a message.

### Build Windows Installer

To generate an installer (`SmartProxy-Installer.exe`), make sure the prerequisites below are satisfied, then use Inno Setup on a Windows machine.

#### Prerequisites
*   `SmartProxy.exe` already exists (run `./build-windows.sh` first so the icon-embedded GUI binary is ready).
*   **Inno Setup 6** installed and `ISCC` available in PATH (the script auto-detects `%ProgramFiles(x86)%\Inno Setup 6\ISCC.exe`).

1. Install **Inno Setup 6**.
2. In the project root, run:
   ```bat
   build-installer.bat
   ```

Generated file:
*   `dist\windows\SmartProxy-Installer.exe`

Installer script location:
*   `installer/windows/SmartProxy.iss`

## 📖 Usage

1.  **Launch the App**: On macOS, open `SmartProxy.app`; on Windows, run `SmartProxy.exe`.
2.  **Open Configuration**:
    *   Click the 🚀 icon in the system tray and select **Open Configuration**.
    *   Or, check the logs for the GUI URL (e.g., `http://127.0.0.1:54321`).
3.  **Setup Interfaces**:
    *   **Default Interface**: Your main internet connection (e.g., `en0`).
    *   **GFW Interface**: Your personal VPN's virtual interface (e.g., `utun6`).
    *   **Company Interface**: Your corporate VPN's interface (e.g., `utun7`).

    On Windows, detection and outbound TCP connections bind both the source IPv4 address and the outgoing interface (`IP_UNICAST_IF`; `IPV6_UNICAST_IF` for IPv6 sockets). Socket binding errors stop the connection and are reported. Some company VPNs redirect connections through a local proxy: if strict binding fails with a ConnectEx address error, SmartProxy accepts that local redirect only when the Windows route for the destination selects the configured interface, checked before and after connecting, and the connected socket has a loopback source address. This prevents another VPN's source address from being mistaken for the company interface. Detection logs identify this local redirect path. Detection tests reachability (Google port 80, or the first company domain on port 80/443); it does not identify a VPN vendor or prove a unique physical path through VPN drivers.

    On macOS and Windows, SmartProxy caches interface indices and IP addresses and subscribes to system network change notifications (macOS SystemConfiguration; Windows IP Helper interface and unicast address notifications). Notifications invalidate the cache immediately; consecutive notifications are coalesced for a background refresh. New connections use cached state when available. An unavailable interface is queried again on the next connection, and interface-related connection errors trigger a fresh lookup with at most one retry when the binding changes. Builds without an active observer query the interface for each connection.

    VPNs can connect after SmartProxy starts or reconnect under the same interface name without restarting SmartProxy. If the configured interface cannot be found or queried, the connection fails. If the VPN's interface name changes, select its current name in settings. Existing connections must reconnect to use the current interface state.

4.  **Configure Rules**:
    *   Add company domains to the **Company Domains** list.
    *   Add custom blocked sites to **Extra GFW Domains**.
    *   Hit **Save** (or `Cmd+S`) to apply changes immediately.

5.  **Configure DNS per route**:
    *   SOCKS clients must send hostnames (remote DNS / `socks5h`) for domain routing and DNS splitting. HTTP CONNECT hostnames use the same logic. Requests containing an IP address skip DNS resolution.
    *   **Default DNS**, **GFW DNS**, and **Company DNS** accept an HTTPS DNS-over-HTTPS endpoint. DNS requests and destination connections use the same selected interface. An active GFW upstream proxy resolves its own destination names instead.
    *   Leave a DNS field blank or set it to `system` to retain the OS resolver, including scoped company VPN DNS. Existing configurations keep this behavior until an endpoint is configured.
    *   Optional **DNS bootstrap IPs** connect directly to the DNS service without first resolving its hostname through system DNS. HTTPS still validates the configured service hostname. Endpoints and bootstrap IPs are entirely user-configured; there are no website-specific DNS overrides.
    *   These settings are stored as `defaultDNS` / `defaultDNSBootstrap`, `gfwDNS` / `gfwDNSBootstrap`, and `companyDNS` / `companyDNSBootstrap` in the user configuration. Bootstrap values are arrays of IP address strings.
    *   DoH resolves IPv4 addresses, matching the current interface address selection. Results are cached up to their DNS TTL (at most five minutes), separately for each interface address, endpoint, and bootstrap configuration. Saving settings or receiving a network change clears the cache. A failed configured DNS query reports an error without silently using another route's DNS.

6.  **Choose an HTTP proxy entry point**:
    *   SmartProxy can be the system HTTP proxy. It excludes its own HTTP and SOCKS5 endpoints from upstream selection and blocks connections back to these listeners, including resolved local aliases. An indirect CONNECT loop is detected when the intermediate proxy preserves the Via header.
    *   **17890 — Routing HTTP proxy**, shown under General Settings, follows the same Default, GFW, Company, bypass, and upstream proxy rules as SOCKS5.
    *   **17891 — Fixed-interface HTTP proxy** uses the interface selected in its own panel (`httpProxyIface`), for both HTTP and HTTPS CONNECT. Domain rules, the GFW upstream proxy, route-specific DoH settings, and VPN local-redirect compatibility are not used. New requests use the current saved interface; existing tunnels keep their connection.
    *   For local access to Feishu or JD Reading, select your Ethernet or Wi-Fi interface and point that app's HTTP proxy to `127.0.0.1:17891`. In the default TCP/UDP mode, DNS server IPs default to the selected adapter's Windows configuration or its scoped macOS resolver. Optional `httpProxyDNS` is an array of explicit IPv4 DNS server addresses. TCP and UDP DNS queries start together against the same server, both bound to the selected adapter and its source IPv4 address. The first valid IPv4 answer cancels the other query. If both fail or the shared three-second deadline expires, the proxy tries the next configured server. There is no fallback to the system resolver, another interface, or public DNS servers. Missing DNS settings or an unavailable interface produce HTTP 502 errors and logs.
    *   To enable **DNS over HTTPS (DoH)** for 17891, select **Use DNS over HTTPS (DoH)** in **Fixed HTTP Proxy**, enter the resolver’s HTTPS URL and at least one matching Bootstrap IPv4 address, then save. For example, use `https://dns.alidns.com/dns-query` with `223.5.5.5, 223.6.6.6`. The settings are `httpProxyDoHEnabled`, `httpProxyDoH`, and `httpProxyDoHBootstrap`. The proxy connects directly to the supplied IPs on the selected interface and verifies the TLS certificate against the URL host. On a cache miss, the proxy queries all distinct Bootstrap IPs concurrently using separate HTTPS connection pools. The first validated IPv4 answer cancels the remaining queries. Errors and negative answers from one server leave the other queries running. If all IPs fail, the proxy returns HTTP 502 without plaintext DNS fallback. Turning off DoH restores the TCP/UDP settings.
    *   The fixed-interface path currently resolves and connects over IPv4. Both HTTP proxies run for the application's lifetime, independently of the SOCKS start/stop control.

## 📝 License

Copyright © 2026-2027 MarioStudio.
This project is licensed under the MIT License - see the [LICENSE](LICENSE) file for details.
