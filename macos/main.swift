import Foundation
import SystemConfiguration
import Security

// The only input from the app is the lifetime of an XPC session. Network
// service IDs and proxy dictionaries always come from SystemConfiguration.
typealias Settings = [String: Any]
let endpoint: Settings = ["HTTPEnable": 1, "HTTPProxy": "127.0.0.1", "HTTPPort": 17890,
                          "HTTPSEnable": 1, "HTTPSProxy": "127.0.0.1", "HTTPSPort": 17890]
let protocols = ["HTTP", "HTTPS"]

func matches(_ settings: Settings, _ prefix: String) -> Bool {
    ["Enable", "Proxy", "Port"].allSatisfy { suffix in
        let key = prefix + suffix
        return (settings[key] as? NSObject)?.isEqual(endpoint[key]) == true
    }
}

struct Lease {
    let key: String
    let original: Settings?
    let applied: Settings

    init?(key: String, current: Settings?) {
        var before = current ?? [:]
        for name in protocols {
            if matches(before, name) {
                for suffix in ["Enable", "Proxy", "Port"] { before.removeValue(forKey: name + suffix) }
            } else if (before[name + "Enable"] as? NSNumber)?.boolValue == true {
                return nil // Keep VPN-provided proxies.
            }
        }
        for field in ["ProxyAutoConfigEnable", "ProxyAutoDiscoveryEnable", "SOCKSEnable"] {
            if (before[field] as? NSNumber)?.boolValue == true { return nil }
        }
        self.key = key
        original = current == nil ? nil : before
        applied = before.merging(endpoint) { _, new in new }
    }

    func restored(_ current: Settings) -> Settings? {
        var next = current
        for name in protocols where matches(current, name) {
            for suffix in ["Enable", "Proxy", "Port"] {
                let field = name + suffix
                next[field] = original?[field]
            }
        }
        return next.isEmpty && original == nil ? nil : next
    }
}

final class Monitor {
    let read: (String) -> Settings?
    let write: (String, Settings?) -> Bool
    var lease: Lease?
    var changed: String?

    init(read: @escaping (String) -> Settings?, write: @escaping (String, Settings?) -> Bool) {
        self.read = read
        self.write = write
    }

    func primary() -> String? {
        let global = read("State:/Network/Global/IPv4") ?? read("State:/Network/Global/IPv6")
        guard let device = global?["PrimaryInterface"] as? String, device.hasPrefix("utun"),
              let id = global?["PrimaryService"] as? String, UUID(uuidString: id) != nil else { return nil }
        return "State:/Network/Service/" + id + "/Proxies"
    }

    func release() -> Bool {
        guard let owned = lease else { return true }
        if let current = read(owned.key), protocols.contains(where: { matches(current, $0) }) {
            let next = owned.restored(current)
            guard write(owned.key, next) else { return false }
        }
        lease = nil
        return true
    }

    func refresh() {
        let key = primary()
        if key != changed { changed = nil }
        if let previous = lease, previous.key != key, !release() { return }
        guard let key = key, changed == nil else { return }
        let current = read(key)
        if let owned = lease, let settings = current {
            if protocols.allSatisfy({ matches(settings, $0) }) { return }
            // A VPN can republish its baseline during a reconnect. Respect
            // partial edits and replacement proxies from other applications.
            if protocols.contains(where: { matches(settings, $0) }) ||
                protocols.contains(where: { name in
                    ["Enable", "Proxy", "Port"].contains { suffix in
                        let key = name + suffix
                        return settings[key] != nil && (settings[key] as? NSObject)?.isEqual(owned.original?[key]) != true
                    }
                }) {
                if release() { changed = key }
                return
            }
        }
        lease = nil
        guard let next = Lease(key: key, current: current), primary() == key,
              NSDictionary(dictionary: read(key) ?? [:]).isEqual(to: current ?? [:]) else { return }
        if NSDictionary(dictionary: next.applied).isEqual(to: current ?? [:]) || write(key, next.applied) {
            lease = next
        }
    }
}

#if TEST
runTests()
#else
let service = "studio.mario.smartproxy.vpn"

// Both peers run the same signed executable. Pin the running code, including
// for local builds where no developer Team ID is available.
func peerRequirement() -> String {
    var code: SecCode?
    var binary: SecStaticCode?
    var info: CFDictionary?
    guard SecCodeCopySelf([], &code) == errSecSuccess, let code = code,
          SecCodeCopyStaticCode(code, [], &binary) == errSecSuccess, let binary = binary,
          SecCodeCopySigningInformation(binary, [], &info) == errSecSuccess,
          let hash = (info as? [String: Any])?[kSecCodeInfoUnique as String] as? Data,
          hash.count == 20 else { exit(1) }
    return "cdhash H\"" + hash.map { String(format: "%02x", $0) }.joined() + "\""
}

@objc protocol VPNControl {
    func begin(reply: @escaping (Bool) -> Void)
    func end(reply: @escaping (Bool) -> Void)
}

func runClient() -> Never {
    let connection = NSXPCConnection(machServiceName: service, options: .privileged)
    connection.setCodeSigningRequirement(peerRequirement())
    connection.remoteObjectInterface = NSXPCInterface(with: VPNControl.self)
    connection.invalidationHandler = { exit(1) }
    connection.interruptionHandler = { exit(1) }
    connection.resume()
    guard let remote = connection.remoteObjectProxyWithErrorHandler({ _ in exit(1) }) as? VPNControl else { exit(1) }
    remote.begin { ok in
        guard ok else { exit(1) }
        DispatchQueue.global().async {
            var byte: UInt8 = 0
            while read(STDIN_FILENO, &byte, 1) < 0 && errno == EINTR {}
            remote.end { released in exit(released ? 0 : 1) }
        }
    }
    withExtendedLifetime(connection) { dispatchMain() }
}

if CommandLine.arguments == [CommandLine.arguments[0], "--client"], getuid() != 0 { runClient() }
guard CommandLine.arguments.count == 1, getuid() == 0 else { exit(1) }
var owner: UUID?
let store: SCDynamicStore = SCDynamicStoreCreate(nil, "SmartProxy VPN" as CFString, { _, _, _ in
    if owner != nil { monitor.refresh() }
}, nil)!
let monitor: Monitor = Monitor(read: { SCDynamicStoreCopyValue(store, $0 as CFString) as? Settings },
                      write: { key, value in
    if let value = value { return SCDynamicStoreSetValue(store, key as CFString, value as CFDictionary) }
    return SCDynamicStoreRemoveValue(store, key as CFString)
})
let patterns = ["^State:/Network/Global/IPv[46]$", "^State:/Network/Service/[^/]+/Proxies$"]
guard SCDynamicStoreSetNotificationKeys(store, nil, patterns as CFArray),
      SCDynamicStoreSetDispatchQueue(store, .main) else { exit(1) }

final class Session: NSObject, VPNControl {
    let id = UUID()

    func begin(reply: @escaping (Bool) -> Void) {
        DispatchQueue.main.async {
            guard owner == nil || owner == self.id else { reply(false); return }
            owner = self.id
            monitor.refresh()
            reply(true)
        }
    }

    func end(reply: @escaping (Bool) -> Void) {
        DispatchQueue.main.async {
            guard owner == self.id else { reply(true); return }
            let released = monitor.release()
            owner = nil
            reply(released)
        }
    }
}

final class Listener: NSObject, NSXPCListenerDelegate {
    func listener(_ listener: NSXPCListener, shouldAcceptNewConnection connection: NSXPCConnection) -> Bool {
        var user: uid_t = 0
        guard SCDynamicStoreCopyConsoleUser(nil, &user, nil) != nil,
              user != 0, user == connection.effectiveUserIdentifier else { return false }
        let session = Session()
        connection.exportedInterface = NSXPCInterface(with: VPNControl.self)
        connection.exportedObject = session
        connection.invalidationHandler = { session.end { _ in } }
        connection.resume()
        return true
    }
}

let delegate = Listener()
let listener = NSXPCListener(machServiceName: service)
listener.setConnectionCodeSigningRequirement(peerRequirement())
listener.delegate = delegate
listener.resume()
dispatchMain()
#endif
