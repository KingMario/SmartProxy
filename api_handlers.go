package main

import (
	"encoding/json"
	"net"
	"net/http"
	"runtime"
)

func gfwListUpdateHandler(p *ProxyServer) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}

		updated, err := p.updateGFWList()
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		json.NewEncoder(w).Encode(map[string]bool{"updated": updated})
	}
}

func setupAPIHandlers(p *ProxyServer) {
	registerAPI(http.DefaultServeMux, p)
}
func registerAPI(mux *http.ServeMux, p *ProxyServer) {
	if p.serviceMode && p.trayBridge != nil {
		mux.Handle("/api/system-proxy", p.trayBridge)
	} else if !p.serviceMode && p.proxyControl != nil {
		mux.Handle("/api/system-proxy", p.proxyControl)
	}
	if !p.serviceMode && credentialManager != "" {
		mux.Handle("/api/diagnostics", newDiagnostics(p))
	}
	mux.HandleFunc("/api/connections", p.handleConnections)
	mux.HandleFunc("/api/portal/check", p.handlePortalCheck)
	mux.HandleFunc("/api/route-traces", p.handleTraces)
	mux.HandleFunc("/api/dns-cache", p.handleDNSCache)
	mux.HandleFunc("/api/quality", p.handleQuality)
	mux.HandleFunc("/api/route-history", p.handleHistory)
	mux.HandleFunc("/api/interfaces", func(w http.ResponseWriter, r *http.Request) {
		ifaces, _ := net.Interfaces()
		var list []map[string]interface{}
		for _, iface := range ifaces {
			addrs, _ := iface.Addrs()
			if len(addrs) > 0 {
				list = append(list, map[string]interface{}{"name": iface.Name, "index": iface.Index})
			}
		}
		json.NewEncoder(w).Encode(list)
	})

	mux.HandleFunc("/api/config", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" {
			p.configMu.Lock()
			defer p.configMu.Unlock()
			// Older open GUI tabs do not send DNS fields. Preserve them unless explicitly supplied.
			p.mu.RLock()
			cfg := Config{
				Hybrid:                p.Config.Hybrid,
				InterfaceRules:        append([]InterfaceRule(nil), p.Config.InterfaceRules...),
				AutoAlternative:       p.Config.AutoAlternative,
				HTTPProxyDoHEnabled:   p.Config.HTTPProxyDoHEnabled,
				HTTPProxyDoH:          p.Config.HTTPProxyDoH,
				HTTPProxyDoHBootstrap: append([]string(nil), p.Config.HTTPProxyDoHBootstrap...),
				HTTPProxyDNS:          append([]string(nil), p.Config.HTTPProxyDNS...),
				DefaultDNS:            p.Config.DefaultDNS, DefaultDNSBootstrap: append([]string(nil), p.Config.DefaultDNSBootstrap...),
				GFWDNS: p.Config.GFWDNS, GFWDNSBootstrap: append([]string(nil), p.Config.GFWDNSBootstrap...),
				CompanyDNS: p.Config.CompanyDNS, CompanyDNSBootstrap: append([]string(nil), p.Config.CompanyDNSBootstrap...),
			}
			// JSON decoding can reuse a slice's backing array. Never mutate
			// settings in use by an active dial, even on a rejected save.
			cfg.Hybrid.Default.Bootstrap = append([]string(nil), cfg.Hybrid.Default.Bootstrap...)
			cfg.Hybrid.GFW.Bootstrap = append([]string(nil), cfg.Hybrid.GFW.Bootstrap...)
			p.mu.RUnlock()
			if err := json.NewDecoder(r.Body).Decode(&cfg); err != nil {
				http.Error(w, "invalid configuration JSON", http.StatusBadRequest)
				return
			}
			if p.zeroConfig {
				cfg = operationalConfig(cfg)
			}
			if err := validateDNSConfig(cfg); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			if err := validateHTTPProxyConfig(cfg); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			if p.proxyPorts().self(proxyAddress(cfg.GFWProxy)) || (cfg.Hybrid.UseUpstream && p.proxyPorts().self(proxyAddress(cfg.Hybrid.Upstream))) {
				http.Error(w, errProxyLoop.Error(), http.StatusBadRequest)
				return
			}
			var pending net.Listener
			if p.zeroConfig {
				p.mu.RLock()
				startFixed := cfg.Hybrid.FixedHTTP && p.directHTTPListener == nil
				p.mu.RUnlock()
				if p.serviceMode {
					if cfg.Port < 1 || cfg.Port > 65535 {
						http.Error(w, "SOCKS5 port must be between 1 and 65535", 400)
						return
					}
					p.mu.RLock()
					bind := cfg.AutoStart && (!p.running || cfg.Port != p.Config.Port)
					p.mu.RUnlock()
					if bind {
						ln, err := net.Listen("tcp4", p.listenAddress(cfg.Port))
						if err != nil {
							http.Error(w, "Cannot open SOCKS5 port", 409)
							return
						}
						pending = ln
						defer func() {
							if pending != nil {
								pending.Close()
							}
						}()
					}
				}
				if startFixed {
					if err := p.startDirectHTTPProxy(); err != nil {
						http.Error(w, "Cannot open HTTP 17891", 409)
						return
					}
				}
				if err := saveOperationalConfig(p.configPath, cfg); err != nil {
					if startFixed {
						p.stopFixedHTTP()
					}
					http.Error(w, "failed to save configuration", 500)
					return
				}
				if !cfg.Hybrid.FixedHTTP {
					p.stopFixedHTTP()
				}
			}
			p.mu.Lock()
			if p.serviceMode && (pending != nil || !cfg.AutoStart) {
				if p.listener != nil {
					p.listener.Close()
				}
				p.listener = pending
				p.running = pending != nil
				if pending != nil {
					go p.acceptSOCKS(pending)
					pending = nil
				}
			}
			p.Config = cfg
			p.quality.history.invalidate()
			p.mu.Unlock()
			p.resetDNS()
			if !p.zeroConfig && p.saveConfig() != nil {
				http.Error(w, "failed to save configuration", http.StatusInternalServerError)
				return
			}
			w.WriteHeader(http.StatusOK)
			return
		}
		p.mu.RLock()
		json.NewEncoder(w).Encode(struct {
			Config
			ZeroConfig             bool `json:"zeroConfig"`
			VPNProtectionSupported bool `json:"vpnProtectionSupported"`
		}{p.Config, p.zeroConfig, runtime.GOOS == "windows" || runtime.GOOS == "darwin"})
		p.mu.RUnlock()
	})

	mux.HandleFunc("/api/status", func(w http.ResponseWriter, r *http.Request) {
		p.mu.RLock()
		p.logMu.Lock()
		json.NewEncoder(w).Encode(map[string]interface{}{
			"running":             p.serviceMode || p.running,
			"serviceMode":         p.serviceMode,
			"socksRunning":        p.running,
			"portal":              p.portalView(),
			"systemProxyControl":  (p.proxyControl != nil && !p.serviceMode) || p.trayBridge != nil,
			"connectionMonitor":   connectionMonitorSupported,
			"routeTracing":        true,
			"qualityMonitor":      true,
			"credentialManager":   desktopManager(p),
			"port":                p.Config.Port,
			"httpProxyPort":       p.httpProxyPort,
			"httpProxyIface":      p.Config.HTTPProxyIface,
			"directHttpProxyPort": p.directHTTPProxyPort,
			"logs":                p.logBuffer,
		})
		p.logMu.Unlock()
		p.mu.RUnlock()
	})

	mux.HandleFunc("/api/logs/clear", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		p.clearLogs()
		w.WriteHeader(http.StatusOK)
	})

	if p.serviceMode {
		return
	}
	mux.HandleFunc("/api/start", func(w http.ResponseWriter, r *http.Request) {
		if err := p.Start(); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusOK)
	})

	mux.HandleFunc("/api/stop", func(w http.ResponseWriter, r *http.Request) {
		p.Stop()
		w.WriteHeader(http.StatusOK)
	})

	mux.HandleFunc("/api/restart", func(w http.ResponseWriter, r *http.Request) {
		if err := p.Restart(); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusOK)
	})

	if !p.zeroConfig {
		mux.HandleFunc("/api/autodetect-gfw", func(w http.ResponseWriter, r *http.Request) {
			iface := p.AutoDetectGFWIface()
			p.mu.Lock()
			p.Config.GFWIface = iface
			p.mu.Unlock()
			p.saveConfig()
			json.NewEncoder(w).Encode(map[string]string{"iface": iface})
		})
	}
	mux.HandleFunc("/api/detect-system-proxy", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(p.systemProxyInfo(detectSystemProxy()))
	})

	if !p.zeroConfig {
		mux.HandleFunc("/api/gfwlist/update", gfwListUpdateHandler(p))

		mux.HandleFunc("/api/autodetect-company", func(w http.ResponseWriter, r *http.Request) {
			iface := p.AutoDetectCompanyIface()
			p.mu.Lock()
			p.Config.CompanyIface = iface
			p.mu.Unlock()
			p.saveConfig()
			json.NewEncoder(w).Encode(map[string]string{"iface": iface})
		})
	}
	mux.HandleFunc("/", serveEmbeddedFrontend)
}
