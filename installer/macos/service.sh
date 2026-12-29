#!/bin/bash
# Run via sudo from the account that should manage the service.
set -euo pipefail
[[ $(uname) == Darwin && $EUID == 0 && ${SUDO_UID:-0} != 0 ]] || exit 2
operator=$SUDO_USER
domain=gui/$SUDO_UID
base='/Library/Application Support/SmartProxy Service'
state="$base/state"
label=local.smartproxy.service
plist="/Library/LaunchDaemons/$label.plist"
userhome=$(sudo -Hu "$operator" /bin/sh -c 'printf %s "$HOME"')
agent="$userhome/Library/LaunchAgents/$label.tray.plist"
account=_smartproxy
if [[ $1 == remove ]]; then
    [[ $(cat "$base/operator") == "$SUDO_UID" ]]
    launchctl bootout "$domain/$label.tray" || true
    launchctl bootout "system/$label" || true
    sudo -u "$operator" rm -f "$agent"
    rm -f "$plist"
    exit
fi
[[ $1 == install && -f $2 && -f $3 && ! -e $base && ! -L $base && ! -e $plist && ! -L $plist && ! -e $agent && ! -L $agent ]] || exit 2
launchctl print "$domain" >/dev/null
if id "$account" >/dev/null 2>&1; then echo 'Service account already exists' >&2; exit 1; fi
uid=499
while id "$uid" >/dev/null 2>&1; do (( --uid > 400 )) || exit 1; done
dscl . -create "/Users/$account"
dscl . -create "/Users/$account" UniqueID "$uid"
dscl . -create "/Users/$account" PrimaryGroupID 1
dscl . -create "/Users/$account" UserShell /usr/bin/false
dscl . -create "/Users/$account" NFSHomeDirectory /var/empty
dscl . -create "/Users/$account" IsHidden 1
mkdir -m 755 "$base"
echo "$SUDO_UID" >"$base/operator"
install -o root -g wheel -m 755 "$2" "$base/proxyd"
install -o root -g wheel -m 755 "$3" "$base/tray"
mkdir -m 700 "$state"
chown "$account" "$state"
chmod +a "user:$operator allow read,execute,readattr,readextattr,readsecurity,file_inherit,directory_inherit" "$state"
# Read the desktop file as the operator, never follow user links as root.
cfg="$userhome/.smart-proxy/config.json"
if sudo -u "$operator" test -f "$cfg"; then
    sudo -u "$operator" /usr/bin/osascript -l JavaScript - "$cfg" <<'JS' > "$state/config.json"
function run(args) {
    ObjC.import('Foundation')
    const raw = $.NSString.stringWithContentsOfFileEncodingError(args[0], 4, null)
    const {port,autoStart,verboseLog,interfaceRules,hybrid} = JSON.parse(ObjC.unwrap(raw))
    return JSON.stringify({port,autoStart,verboseLog,interfaceRules,hybrid})
}
JS
    chown "$account" "$state/config.json"
fi
cat > "$plist" <<EOF
<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict>
<key>Label</key><string>$label</string>
<key>UserName</key><string>$account</string>
<key>ProgramArguments</key><array><string>$base/proxyd</string><string>-state-dir</string><string>$state</string></array>
<key>KeepAlive</key><true/>
<key>ThrottleInterval</key><integer>10</integer>
</dict></plist>
EOF
chown root:wheel "$plist"
chmod 644 "$plist"
sudo -u "$operator" mkdir -p "$userhome/Library/LaunchAgents"
sudo -u "$operator" tee "$agent" >/dev/null <<EOF
<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict>
<key>Label</key><string>$label.tray</string>
<key>ProgramArguments</key><array><string>$base/tray</string><string>-tray</string><string>-state-dir</string><string>$state</string></array>
<key>KeepAlive</key><dict><key>SuccessfulExit</key><false/></dict>
<key>ThrottleInterval</key><integer>10</integer>
<key>RunAtLoad</key><true/>
</dict></plist>
EOF
plutil -lint "$plist"
sudo -u "$operator" plutil -lint "$agent"
launchctl bootstrap system "$plist"
for i in {1..30}; do
    if sudo -u "$operator" test -r "$state/console.json"; then
        launchctl bootstrap "$domain" "$agent"
        exit 0
    fi
    sleep 1
done
echo 'Check service.log and run remove before retrying.' >&2
exit 1
