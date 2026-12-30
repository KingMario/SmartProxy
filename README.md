# 🚀 SmartProxy

**SmartProxy** is a cross-platform network utility (macOS + Windows) designed to solve the complexity of managing multiple network environments simultaneously. It acts as an intelligent router that sits between your applications and your various network interfaces (Company VPN, Personal VPN/GFW, and Direct/Local), allowing seamless access to all resources without manual switching.

## 🌟 Key Features

*   **Hybrid routing** is the default on Windows and macOS. Public domains race DNS and TCP on eligible exits. GFWList sites prefer VPN exits. No VPN brand or manual network setup is required.
*   **VPN Connection Protection** respects specific routes and known physical peer paths without requiring elevated privileges.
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

### Automatic system proxy (desktop)

In **General**, select **Manage system proxy automatically** to use `127.0.0.1:17890` immediately and after the HTTP listener starts on future launches. The checkbox controls management. The status underneath shows whether the proxy already points here, even if configured manually. No Save is required.

Windows uses the current user's WinINet settings. WinHTTP stays unchanged. macOS sets HTTP and HTTPS on the first active physical service in service order. Authenticated services are left alone. The status reports the effective global HTTP and HTTPS endpoints.

On macOS 13 or newer, install the complete app in `/Applications`. Enabling automatic management registers the bundled SmartProxyVPN launch daemon through SMAppService. Approve SmartProxy in **System Settings → General → Login Items & Extensions** under background activity. macOS retains the approval across restarts. If approval is revoked, re-enable the item there. A replacement helper or a changed launch daemon configuration may require registration and approval again.

The desktop runs as the logged-in user. The privileged service accepts a session from the matching SmartProxyVPN client for the console user. It manages runtime HTTP and HTTPS settings on the primary utun service, including reconnects. Existing bypass lists, other active VPN proxies, PAC, DNS, routes and VPN connections are left alone. SmartProxy uses system routing for private IP addresses. Switching away from a tunnel, disabling management or exiting releases the runtime settings. Background registration remains available for the next session. Disable the background item in System Settings before uninstalling the app.

The macOS build uses Swift and Go. Run `swiftc -D TEST macos/main.swift macos/VPNProxyTests.swift -o "$TMPDIR/SmartProxyVPNTests" && "$TMPDIR/SmartProxyVPNTests"` to exercise the helper with an in-memory network store.

In [service mode](installer/SERVICE.md), the signed-in operator's tray applies this preference after verifying the service on port 17890. It releases the settings on service shutdown or loss of contact and reapplies them on recovery. SmartProxy preserves your proxy exceptions. Private IPv4 requests sent to SmartProxy follow system routes.

Turning management off or quitting from the tray restores the previous settings for endpoints still under SmartProxy's control. If an existing manual proxy already pointed to this listener, SmartProxy disables it on release. On macOS a previously empty disabled proxy may retain an inactive address. The preference and recovery information live next to the desktop configuration in `config.json.system-proxy.json`. Forced termination may leave the proxy pointing to the stopped application. Relaunch SmartProxy and quit normally to restore it.

### Optional interface rules

Open **Interface Rules**, choose **Add rule**, enter a domain without a URL scheme
or path, select the adapter and save. HTTP 17890 and SOCKS5 apply the most
specific domain suffix on new connections. For example, `example.org` includes
`www.example.org` and excludes `otherexample.org`. The new `interfaceRules`
array is independent of legacy settings. Use ASCII or Punycode domain names.

Choose **Auto physical**, **Auto VPN**, or a specific adapter. The first two store portable policies (`@physical` and `@vpn`) and replace separate bypass and extra-GFW lists. For a physical or named exit, **Fallback** allows Hybrid selection if the adapter is unavailable. For Auto VPN it allows system routing when the VPN cannot connect. With fallback off, a missing required exit blocks the connection. Network sign-in, private addresses and specific OS routes retain priority. A redirect to an unrelated domain needs its own rule.

### Hybrid settings

* A fresh installation uses interface DNS. Each eligible network resolves its own addresses and uses the same interface for TCP. Within one interface, up to three DNS servers compete using UDP and TCP. System split DNS is checked first where specific routes exist. A system lookup failure does not disable public interface DNS.
* On each interface, SmartProxy collects additional answers for up to 15 ms after the first usable reply, interleaves distinct addresses and races up to three public TCP connections at a time. Only the first connected socket carries application data. A single IP needs no race. For automatic Default routing, if the interface lookup fails or its addresses fail to connect, SmartProxy can retry distinct public IPv4 answers from the system resolver on the same interface. It reuses system answers from the current split-DNS check when available. Manual DNS overrides, pinned exits, GFW routing and captive sign-in skip this step.
* During a network change, Hybrid cancels obsolete selection and retries once with a new network snapshot before handing a socket to the client. Application requests are never replayed.
* When both interface and system DNS return public addresses for a Default or Auto physical destination but the candidates fail or have recent penalties, SmartProxy can send the hostname to public DNS-over-HTTPS resolvers (AliDNS, Google and Cloudflare). These queries run on the selected interface for at most 1.5 seconds, with up to eight supplemental queries across the process. Only new public IPv4 candidates are tried. Auto physical checks for private destinations first and tries distinct public system answers last, after physically resolved candidates. Its supplemental queries and TCP attempts stay on the physical adapter even with interface fallback disabled. This step skips private answers, known internal names, non-public suffixes, specific routes, named interface pins, explicit DNS overrides and captive sign-in. A split-horizon name with public answers from both local sources may reach these providers.
* For each network, interface and host/port, recently failed public addresses take lower priority for 30 seconds. Two passive TLS failures or long unanswered ClientHello waits within ten minutes also lower an address’s priority. A likely TLS success clears that TLS penalty. Lower-priority IPs remain eligible if the others fail. These bounded hints stay in memory and only apply to addresses returned by DNS. An HTTP 403 does not count as a connection failure.
* In **General → Advanced DNS and GFW upstream**, enable DoH for Default or GFW using an HTTPS URL and bootstrap IPv4 addresses. Leave both fields empty for automatic DNS. An optional independent HTTP upstream takes a host and port without credentials. Both overrides default to off.
* Matching GFWList requests use the enabled upstream first, then eligible VPN exits, then the system path. The system path can be a direct connection. Automatic GFWList fallback gives a new system path two seconds for DNS and TCP. Concurrent requests share the probe outcome, then open separate connections. Recent successes allow up to five seconds. A failed attempt pauses system retries for three seconds, rising to 30 seconds on a repeated failure within two minutes. Two recent passive TLS failures without an intervening positive TLS signal also pause retries for 30 seconds. This in-memory state is per network and host/port, shared by HTTP and SOCKS5. VPN and upstream attempts still take priority. Manual Auto VPN rules keep their own fallback behavior. Use a strict Auto VPN rule to prevent that fallback. SmartProxy rejects its own listeners as upstreams.
* The embedded [GFWList](THIRD_PARTY_NOTICES.md) works offline. SmartProxy checks for an update once per day on current exits without using an old interface or custom subscription. Only a validated download replaces the last working list. Unreachable sources are retried after an hour. The console's **About** tab includes the license and bundled list.
* Existing interface rules remain active. Retired company, bypass, extra-GFW, fixed interface, resolver, subscription and upstream settings remain on disk for rollback. The new settings live under `hybrid`. Recreate desired exceptions in **Interface Rules**.

See [experimental service installation](installer/SERVICE.md) for pre-login operation.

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
setups, even when the last attempt failed.

Hybrid selects a physical exit and eligible interfaces with a default route or two complementary half-defaults. The first successful connection wins. Competing setups carry no application payload. A canceled loser does not count as a failed connection. Only one caller races a cold target at a time. Other callers open independent sockets. Cache keys include the network snapshot, entry, domain, port and rule. The in-memory cache holds up to 1,024 choices for two minutes. An interface failure evicts the choice immediately. A setup over 500 ms triggers a new comparison on the next request. No periodic site traffic is generated.

* **TLS feedback** is passive for SOCKS5 and HTTP CONNECT tunnels. A
  ClientHello followed by an early remote close or a clear server fatal
  alert is negative evidence. A ServerHello followed by an exchange of
  protected records suggests a completed handshake. Encrypted alerts can
  resemble application data, so this is only an estimate. Client cancellations,
  ambiguous traces and non-TLS streams do not count as route-level TLS failures.
  If a client closes after waiting at least four seconds for a ServerHello,
  only the temporary IP preference can change.
  No application payload, certificates or keys are stored. No tunnel is
  replayed. Two recent failures without recovery in ten minutes suppress a
  route suggestion. Hybrid temporarily prefers other eligible exits. When all are suspect they compete again. A likely successful exchange resets the failure streak. TLS observations
  appear separately in Live quality and Route history, leaving TCP setup
  metrics unchanged.

* **Active interfaces** shows the physical exit, alternative and live peers with explicit public host routes. A peer using the alternative may indicate nesting. Other services also use host routes. These observations do not identify a VPN client or prove which tunnel carried a given request.
* **Route suggestions** compares active, non-virtual interface candidates
  in the current environment for the same host, port, entry and rule.
  Only Default routes via HTTP or SOCKS5 qualify. The analysis
  uses hourly buckets starting within the last 24 hours and needs at
  least five attempts per candidate. The leading success rate must be
  at least 90%. When alternatives are within 10 percentage points, the
  leader must also have at least 20% and 10 ms faster mean successful
  setup than those alternatives. Setup excludes TLS and server response
  time. Fixed, system, upstream and company routes are excluded.

* Network identification uses the active IPv4 interfaces, addresses, gateway
  and resolver information, plus detected routes. Only a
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
3. **Point applications at SmartProxy**. Use HTTP at `127.0.0.1:17890` or SOCKS5 with remote DNS at `127.0.0.1:1080`. Optional HTTP `127.0.0.1:17891` is disabled by default. Enable it in General. It uses the detected physical exit for public traffic and fails when no unique physical exit is available. Both HTTP listeners run independently of the SOCKS5 start/stop control.
4. **General** retains the SOCKS5 port, auto-start and verbose logging.
5. Inspect **Connections** and **Network Quality → Route history** after a network change. Windows uses the IP Helper routing table and hardware flags. macOS reads hardware ports and the IPv4 routing table.


### VPN Connection Protection

Local and private destinations use the OS. When specific routes are present, automatic HTTP and SOCKS5 give system DNS up to 1.2 seconds to return private or specifically routed addresses. On failure, the selected interface's IPv4 DNS can still resolve the target. Names previously resolved to internal addresses on this network stay on system DNS during failures. This bounded memory resets on network changes. A new name may reach the interface resolver during an outage, including a previously unseen internal name. The fixed HTTP listener uses physical DNS directly.

Public host routes through the physical interface keep their literal IP destinations off the alternative. Other specific routes stay under OS control. The proxy cannot reliably distinguish first-time VPN login requests from ordinary HTTPS. It does not modify routes or control direct TCP, UDP or kernel tunnels. Name-based rules and elevated helpers are unnecessary for this stage.

### Captive portal protection

On a network with one identifiable physical IPv4 exit, SmartProxy checks for sign-in requirements independently of route scoring. Windows reads the system web probe settings and respects disabled active probing. macOS uses the HTTPS CAPPORT API advertised by DHCP option 114 on port 443. Checks use the physical interface for DNS and TCP, without the system proxy, cookies or automatic redirects. A timeout or missing endpoint leaves access unconfirmed.

Both systems also watch plain HTTP responses to local proxy clients on that exit. HTTP 511 or redirects from two distinct sites to the same third host within 30 seconds suggest a portal. A single ordinary website redirect is insufficient. Without an active endpoint, HTTPS-only traffic may leave a portal undetected.

When prompted, complete sign-in yourself through the system network prompt. SmartProxy pins detected sign-in hosts and observed HTTP redirect targets to physical DNS and TCP across both HTTP listeners and SOCKS5. It does not submit credentials, inspect encrypted content or change OS routing. Physical and system path samples are excluded from learning during the initial check and sign-in. Portal pins stay in memory and expire after five minutes without fresh evidence or when the network changes.

A portal can cause the OS resolver to cache its private IPv4 address for unrelated public sites. During sign-in and for up to five minutes after a successful check, SmartProxy rechecks matching answers against the physical interface DNS. **Diagnostics → Route traces** shows the decision as **Portal DNS**. A fresh address allows normal routing to resume. Other private answers and explicit portal access are preserved. After sign-in a failed recheck returns a DNS error rather than connecting to an unverified gateway. Only the current network's observed portal addresses qualify. This feature does not flush OS caches or rewrite literal IP destinations. A portal that was never observed cannot be recognized from a cached address alone.

Checks run about every 15 seconds during sign-in and every two minutes when online. **Check again** requests an earlier check. A successful check releases protection and clears cached DNS. A bridged VM may need its own authentication. The host proxy only controls requests sent through it.

### Local route traces

Open **Diagnostics → Route traces** in the Windows or macOS desktop or service console. No API key is required. Search by domain, connection request ID, interface, resolver or IP. **Connections** shows the ID in session details. Failures and verbose connection logs also carry IDs. One ID covers a domain dial across retries and competing exits. A single CONNECT tunnel can carry many HTTP requests.

Expand **DNS sources** and **Candidate IPs** for statistics across the filtered connections. The timeline shows offsets from dial start and elapsed times. System lookups follow OS policy. An interface label identifies the candidate route, not necessarily the adapter used by the OS resolver. Parallel replies can overlap, some addresses never get dialed, and canceled attempts are counted separately. TLS observations are estimates and reveal no HTTPS status.

The view refreshes every five seconds and shows up to 256 recent domain dials in the 30-minute Network Quality buffer, with up to 48 steps and 12 addresses per step. Clearing live Network Quality clears those traces. Captive portal traffic excluded from Network Quality is omitted. Route History retains aggregates only.

Desktop users can opt in per Live question to share up to eight selected traces (20 steps each). Interfaces and IPs are aliased, IP aliases are local to each trace, and request IDs and resolver addresses stay local.

Expand **DNS cache** to see unexpired SmartProxy DoH answers, the bound interface, resolver host and remaining lifetime. The view refreshes every five seconds while open. Search filters the display only. **Clear DNS cache** clears both SmartProxy answer caches, including entries outside the filter. New lookups can repopulate them immediately. System and browser caches, existing connections, traces and routing history remain unchanged. This local view needs no API key and is never attached to a question.

### OpenAI diagnostics (optional, desktop only)

Open **Diagnostics** in the Windows or macOS desktop console. The conversation stays disabled until SmartProxy can read a key. Use a dedicated OpenAI project key and keep it out of the chat.

Click **Set API key** and enter the key in the system dialog. On Windows, paste it into the password field. On macOS, click **Save** to store it in the default keychain. SmartProxy checks the saved value automatically. **Replace API key** uses the same flow. Cancel keeps the existing credential. For manual setup or removal:

* Windows — open **Credential Manager → Windows Credentials → Add a generic credential**. Use `SmartProxy.OpenAI` for the address, `SmartProxy` for the username and the API key for the password. Other programs running as the same user may also read generic credentials.
* macOS — use the account `SmartProxy` and website `smartproxy-openai.invalid` in Passwords. Only internet passwords accessible to the system keychain utility can be read. If the entry is unavailable, use **Keychain Access** to add a password named `SmartProxy.OpenAI` in the login keychain with the same account. This entry takes priority. Passwords may sync through iCloud.

Click **Check key & refresh** after adding, changing or deleting a credential. This checks local availability and format only. SmartProxy reads the credential again for each question. It never returns the key to the web UI. The service console has no diagnostic endpoint.

Choose an evidence source before selecting up to 20 domains. Include a working comparison on the desired interface.

* **Live** uses connections from the last 30 minutes and counts recognized events in the recent log buffer. Restarting the app clears live data.
* **Route History** uses retained hourly aggregates, including data from before a restart. Choose a network and the first and last hours in local time. Both hours are included. The network list shows failed and total attempts in this interval, with the current network first and other active networks ranked by failures. The initial selection spans the current hour and 23 preceding hours. Retention is limited to seven days and 4,096 groups across all networks. The current hour is partial. History does not record individual failure stages or include live log events. Other networks are available for analysis only.
* **Current GFWList** shows whether each observed domain is listed, explicitly excepted, or absent from today's local list, even when reviewing older traffic. The domain matcher supports anchored single-label suffixes and domain-wide exceptions (`@@||`). It does not evaluate regular expressions or path-specific exceptions.
* **Possible Auto VPN rules** works locally without an API key. It compares unlisted Default traffic against successful GFW VPN connections on another exit in the same network and proxy entry. With a shared active process, the window is 30 seconds. Otherwise a failure within five seconds is required. History compares hourly last activity, so timing is approximate. Select a domain to focus the suggestions. Review creates an unsaved Auto VPN rule with system fallback enabled. Check the proposed domain and its subdomains before saving.
* **Possibly related domains** lists up to five candidates across the full snapshot, even outside the search filter. SmartProxy compares connections on the same network and proxy entry. Failures within 60 seconds take priority. Other candidates need to be within 5 seconds, or 30 seconds for a shared active client. Live uses connection start times and optional active socket ownership. History compares hourly last-seen timestamps, so a failure may have occurred earlier. Timing suggests a possible association and cannot establish a browser dependency. No domain list is required.
* Click **Add** to include a candidate. Review selected domains outside the filter before sending. Discovery runs locally and never edits routing rules. Process names, PIDs and correlation events are excluded from the model input. Previously accepted prompt text or conversation history can still mention domains you later deselect.
* Changing the source, network or hours starts a new conversation. The model receives only saved rules matching selected domains, with the most specific domain taking priority. These are today's settings, which may differ from those used during the selected hours. The editor also checks unsaved rules before showing suggestions. A matching parent with the same interface and fallback off already covers its children. An explicit child override or a different fallback setting may still require a change.

 **Send to OpenAI** uses the HTTP proxy on port 17890 and the Responses API (`gpt-5.4-mini`, `store: false`). API charges may apply. The request includes the question, up to six prior exchanges, selected domain names, timestamps, connection and TLS statistics, route IDs, relevant rule domains and fallback settings, and either live log counts or the selected history interval. Raw logs stay local. Avoid putting secrets in the question. Clear the conversation before switching to unrelated cases.

A successful TCP connection or likely TLS handshake cannot establish whether an HTTPS site blocked a request. Review the proposed exit and affected subdomains. **Review in Interface Rules** updates the draft with fallback disabled. Check existing unsaved changes before clicking **Save**. Only new connections use the saved rules.

### Optional Chrome network evidence

1. Open `chrome://extensions`, enable Developer mode and choose **Load unpacked**. Select the [chrome-extension](chrome-extension) directory containing manifest.json. No extension build is required. Reopen DevTools if it was already open.
2. In the affected tab open DevTools → **SmartProxy** (look under the overflow menu). Click **Start recording**, reload and reproduce the problem. Click **Stop** before browsing elsewhere. Recording follows navigations in this tab for up to five minutes or 1,000 completed HTTP(S) requests with DNS names. **Clear** discards the panel buffer. Closing DevTools also discards it.
3. Review the table and choose **Export JSON**. This creates a local file containing domain names, timestamps, resource types, status codes, protocol, error categories and timings. Domain names may identify private services. Delete the file after use. The extension has no host permissions or network upload code. It does not export full URLs, headers, cookies, bodies, form values or console messages.
4. In the updated desktop **Diagnostics** select Live or the appropriate Route History hours and network. Expand **Chrome network report** and import the JSON. The preview is local. Choose domains with matching proxy data, review up to 40 requests (errors first, then slowest) and check **Attach preview to next question only** before sending. Changing domains resets consent. A follow-up may still include the previous answer in conversation history.
5. Include observed symptoms such as a disabled button or a verification error code in your question. Omit login details. Browser evidence and proxy statistics overlap by host and time only. Direct or cached requests may have no corresponding proxy connection. A missing status or timing is inconclusive. Connect includes TLS and Wait measures time after sending until the response starts. A downloaded script may still fail during execution.

Run `node --test chrome-extension.test.mjs` with Node 24 after installing frontend dependencies to test the panel with simulated DevTools events and the report importer.

## 📝 License

Copyright © Mario Studio 2026–2028.
SmartProxy code uses the [MIT License](LICENSE). See [third-party notices](THIRD_PARTY_NOTICES.md) for bundled data.
