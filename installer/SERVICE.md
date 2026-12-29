# SmartProxy service preview

Use a test machine. Close the standalone app first and ensure the ports are
free. Service setup leaves VPN clients alone. The service listens on
IPv4 loopback. HTTP 17890 starts with the service. HTTP 17891 is optional and disabled by default. In General, **Enable SOCKS5** and **SOCKS5 Port** take effect on Save.
The existing autoStart setting is reused for this switch. A busy SOCKS5
port does not prevent HTTP from starting. Choose another port and save again. All local users can use the proxy ports.

Only the installing operator and privileged accounts should have access to
the service data. Use **Open Configuration** in the tray to obtain a one-use
login ticket. The tray hosts the console even when the service is stopped.
Start, Stop and Restart control the entire system service via Windows SCM
or macOS launchd and may prompt for administrator approval. Stop disconnects
proxy clients but does not disable startup on the next boot. Settings and
logs require a live service. The same browser tab reconnects automatically.
After upgrading, start the matching tray and daemon versions together.
Quitting the tray leaves
the proxy running. Treat console.json and the state directory as private.
The new service has its own history. Installation copies the port, SOCKS5
startup flag, logging preference, Hybrid options and optional interface rules.

## Automatic system proxy

Use **Manage system proxy automatically** in General or in the operator's tray.
The tray shares the desktop preference and recovery file. Before login the
service can accept explicit proxy connections. Only the logged-in operator's
tray changes proxy settings. On Windows this affects the current user's
WinINet settings. On macOS it affects HTTP and HTTPS on the first active
physical network service and requires permission to edit that service.

The tray checks the listener on 127.0.0.1:17890 once per second using a
signed challenge. It releases the proxy when the service removes its endpoint,
after two missed checks, or when you quit the tray. A healthy service can
reclaim it while the preference is enabled. An existing manual setting pointing
to this listener is disabled on release. Other previous settings are restored
for endpoints still managed by SmartProxy. Existing bypass entries are preserved. Private IPv4 requests sent to SmartProxy follow system routes. If the tray itself is forcibly killed, start it again to reconcile
settings. Until then you may need to disable the proxy manually.

## Windows

Build from the repository root after installing frontend dependencies.

```powershell
npm.cmd --prefix frontend run build
rsrc.exe -ico assets/tray.ico -o SmartProxy.syso
go build -ldflags '-H=windowsgui' -o dist/windows/SmartProxy-Service.exe .
Remove-Item -LiteralPath SmartProxy.syso
```

In elevated PowerShell under the intended account, install from a trusted build.

```powershell
.\installer\windows\service.ps1 Install -Source .\dist\windows\SmartProxy-Service.exe
Get-Service SmartProxy
```

The SCM service runs as LocalService with a service-specific SID. The current
user's Run entry starts the tray on next login. To start it now from a normal shell run

```powershell
& "$env:ProgramFiles\SmartProxy Service\SmartProxy-Service.exe" -tray -state-dir "$env:ProgramFiles\SmartProxy Service\state"
```

To upgrade a running Windows service, quit the tray and run the following
command in elevated PowerShell with a trusted build. Restart the tray from
a normal shell using the command above.

```powershell
.\installer\windows\service.ps1 Upgrade -Source .\dist\windows\SmartProxy-Service.exe
```

The upgrade skips identical builds and restores the old executable if the
new service fails to start. After a successful start it keeps the two latest
rollback executables named `previous-yyyyMMddHHmmss.exe` in the service
directory. It leaves configuration, history, and desktop backups alone.
To revert a build, use Upgrade with the saved executable as the source.

To remove the service quit the tray and run `.\installer\windows\service.ps1 Remove`
as the same elevated operator. The previous login entry is restored if still
managed by this script. Start the standalone app manually. Archive the retained
Program Files installation directory before reinstalling.

## macOS

Disable any old standalone login item first. Run these commands from a logged-in
operator's Terminal on the Mac. The daemon build omits AppKit and the tray.

```sh
bash build.sh
go build -tags headless -o SmartProxy-daemon .
sudo bash installer/macos/service.sh install ./SmartProxy-daemon ./SmartProxy.app/Contents/MacOS/SmartProxy
sudo launchctl print system/local.smartproxy.service
```

This creates a hidden service account, a system LaunchDaemon and a per-user
LaunchAgent. Use `sudo bash installer/macos/service.sh remove` to unload both
and remove their plists. Restore the prior login item and start the desktop app.
The account and protected data under /Library/Application Support/SmartProxy Service
remain for review. This first-install script refuses to overwrite them.
Native launch, ACL inheritance, login and sleep/wake still require Mac testing.
