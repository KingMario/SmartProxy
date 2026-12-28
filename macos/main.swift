import Foundation
import SystemConfiguration

// The only input from the app is the lifetime of a local socket. Network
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
guard CommandLine.arguments.count == 2, getuid() == 0 else { exit(1) }
var address = sockaddr_un()
address.sun_family = sa_family_t(AF_UNIX)
let path = CommandLine.arguments[1].utf8CString
guard path.count <= MemoryLayout.size(ofValue: address.sun_path) else { exit(1) }
withUnsafeMutableBytes(of: &address.sun_path) { buffer in buffer.copyBytes(from: path.map { UInt8(bitPattern: $0) }) }
let fd = socket(AF_UNIX, SOCK_STREAM, 0)
let result = withUnsafePointer(to: &address) {
    $0.withMemoryRebound(to: sockaddr.self, capacity: 1) {
        connect(fd, $0, socklen_t(MemoryLayout<sockaddr_un>.size))
    }
}
guard result == 0 else { exit(1) }
let store: SCDynamicStore = SCDynamicStoreCreate(nil, "SmartProxy VPN" as CFString, { _, _, _ in
    monitor.refresh()
}, nil)!
let monitor: Monitor = Monitor(read: { SCDynamicStoreCopyValue(store, $0 as CFString) as? Settings },
                      write: { key, value in
    if let value = value { return SCDynamicStoreSetValue(store, key as CFString, value as CFDictionary) }
    return SCDynamicStoreRemoveValue(store, key as CFString)
})
let patterns = ["^State:/Network/Global/IPv[46]$", "^State:/Network/Service/[^/]+/Proxies$"]
guard SCDynamicStoreSetNotificationKeys(store, nil, patterns as CFArray),
      SCDynamicStoreSetDispatchQueue(store, .main) else { exit(1) }
let lifetime = DispatchSource.makeReadSource(fileDescriptor: fd, queue: .main)
lifetime.setEventHandler {
    let ok = monitor.release()
    close(fd)
    exit(ok ? 0 : 1)
}
lifetime.resume()
monitor.refresh()
dispatchMain()
#endif
