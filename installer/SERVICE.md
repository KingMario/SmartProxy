# SmartProxy service preview

Use a test machine. Close the standalone app first and ensure the ports are
free. Keep a way to disable the user proxy if the service stops. Service setup
leaves system proxy settings and VPN clients alone. The service listens on
IPv4 loopback. HTTP 17890 starts with the service. HTTP 17891 is optional and disabled by default. The auto-start
checkbox controls SOCKS5. All local users can use the proxy ports.

Only the installing operator and privileged accounts should have access to
the service data. Use **Open Configuration** in the tray to obtain a one-use
login ticket. Reopen it after a service restart. Quitting the tray leaves
the proxy running. Treat console.json and the state directory as private.
The new service has its own history. Installation copies the port, SOCKS5
startup flag, logging preference, Hybrid options and optional interface rules.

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

For rollback quit the tray and run `.\installer\windows\service.ps1 Remove`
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
