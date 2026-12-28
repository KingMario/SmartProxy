#!/bin/bash
set -e

APP_NAME="SmartProxy"
APP_BUNDLE="${APP_NAME}.app"
BINARY_DEST="${APP_BUNDLE}/Contents/MacOS/${APP_NAME}"
RESOURCE_DIR="${APP_BUNDLE}/Contents/Resources"

echo "🚧 Building ${APP_NAME}..."

echo "🎨 Building frontend..."
(
    cd frontend
    npm run build
)

# Ensure directories exist
mkdir -p "${APP_BUNDLE}/Contents/MacOS"
mkdir -p "${RESOURCE_DIR}"

# Include the original rules and license alongside the embedded copies.
cp frontend/public/licenses/LGPL-2.1.txt THIRD_PARTY_NOTICES.md "${RESOURCE_DIR}/"
if [ -f "gfwlist.txt" ]; then
    cp "gfwlist.txt" "${RESOURCE_DIR}/"
fi

# Build the binary (it will now include embedded assets)
HELPER="${APP_BUNDLE}/Contents/Helpers/SmartProxyVPN"
DAEMONS="${APP_BUNDLE}/Contents/Library/LaunchDaemons"
mkdir -p "$(dirname "$HELPER")" "$DAEMONS"
plutil -lint macos/studio.mario.smartproxy.vpn.plist
cp macos/studio.mario.smartproxy.vpn.plist "$DAEMONS/"
swiftc -O macos/main.swift -o "$HELPER"
codesign --force --sign - "$HELPER"
go build -o "${BINARY_DEST}" .

if [ -f "${BINARY_DEST}" ]; then
    chmod +x "${BINARY_DEST}"
    codesign --force --sign - "${APP_BUNDLE}"
    codesign --verify --deep --strict "${APP_BUNDLE}"
    touch "${APP_BUNDLE}"
    echo "✅ Build successful!"
    echo "📂 App Bundle: ${APP_BUNDLE}"
else
    echo "❌ Build failed."
    exit 1
fi
