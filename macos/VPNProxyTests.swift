import Foundation

// Run with swiftc -D TEST macos/main.swift macos/VPNProxyTests.swift
func runTests() {
    let global = "State:/Network/Global/IPv4"
    let first = UUID().uuidString
    let second = UUID().uuidString
    let a = "State:/Network/Service/\(first)/Proxies"
    let b = "State:/Network/Service/\(second)/Proxies"
    let baseline: Settings = ["FTPPassive": 1, "ExceptionsList": ["internal"], "HTTPEnable": 0]
    var db: [String: Settings] = [a: baseline]
    var writes = 0
    let watcher = Monitor(read: { db[$0] }, write: { db[$0] = $1; writes += 1; return true })
    func select(_ service: String, _ interface: String) {
        db[global] = ["PrimaryInterface": interface, "PrimaryService": service]
        watcher.refresh()
    }
    select(first, "en0")
    assert(writes == 0)
    select(first, "utun8")
    watcher.refresh()
    assert(writes == 1 && protocols.allSatisfy { matches(db[a]!, $0) })
    db[a] = baseline
    watcher.refresh()
    assert(writes == 2)
    select(second, "utun9")
    assert(NSDictionary(dictionary: db[a]!).isEqual(to: baseline) && matches(db[b]!, "HTTP"))
    select(first, "en0")
    assert(db[b] == nil)
    select(first, "utun8")
    db[a]?["HTTPProxy"] = "other"
    watcher.refresh()
    assert(db[a]?["HTTPProxy"] as? String == "other" && db[a]?["HTTPSProxy"] == nil)
    select(first, "en0")
    db[a] = ["ProxyAutoConfigEnable": 1]
    select(first, "utun8")
    assert(db[a]?["HTTPEnable"] == nil)
    db[a] = ["HTTPEnable": 1, "HTTPProxy": "company"]
    watcher.refresh()
    assert(db[a]?["HTTPProxy"] as? String == "company")
    db[a] = nil
    watcher.refresh()
    assert(matches(db[a]!, "HTTPS"))
    db[a] = nil
    select(first, "en0")
    assert(db[a] == nil)
    select(first, "utun7")
    assert(watcher.release() && db[a] == nil)
    print("VPN proxy lifecycle passed")
}
