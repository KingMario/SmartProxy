package main

import (
	"fmt"
	"io"
	"log"
	"net"
	"sync"
	"time"
)

type ProxyServer struct {
	proxyControl        *proxyControl
	trayBridge          *trayBridge
	configMu            sync.Mutex
	serviceMode         bool
	portalWake          chan struct{}
	zeroConfig          bool // immutable after construction
	quality             qualityLog
	traffic             trafficSampler
	sessions            sync.Map // client TCP endpoints -> live proxySession
	dnsOnce             sync.Once
	fixedDNS            *routedDNSResolver
	dns                 *routedDNSResolver
	interfaceCache      *interfaceCache
	Config              Config
	GFWDomains          map[string]bool
	listener            net.Listener
	running             bool
	mu                  sync.RWMutex
	logBuffer           []string
	logMu               sync.Mutex
	configPath          string
	onStatusChange      func(running bool)
	httpListener        net.Listener
	httpProxyPort       int
	directHTTPListener  net.Listener
	directHTTPProxyPort int
}

const httpProxyPortConst = 17890
const directHTTPProxyPortConst = 17891

func (p *ProxyServer) addLog(msg string) {
	p.logMu.Lock()
	defer p.logMu.Unlock()
	ts := time.Now().Format("15:04:05")
	p.logBuffer = append(p.logBuffer, fmt.Sprintf("[%s] %s", ts, msg))
	if len(p.logBuffer) > 100 {
		p.logBuffer = p.logBuffer[1:]
	}
	log.Println(msg)
}

func (p *ProxyServer) clearLogs() {
	p.logMu.Lock()
	defer p.logMu.Unlock()
	p.logBuffer = nil
}

func (p *ProxyServer) Start() error {
	var systemProxy string
	if !p.zeroConfig {
		systemProxy = detectSystemProxy()
	}
	ignoredConfiguredGFWProxy := false

	p.mu.Lock()
	if p.running {
		p.mu.Unlock()
		return fmt.Errorf("server already running")
	}

	if p.Config.GFWProxy != "" && (systemProxy == "" || (proxyPorts{configured: p.Config.Port}).self(proxyAddress(p.Config.GFWProxy))) {
		p.Config.GFWProxy = ""
		p.quality.history.invalidate()
		ignoredConfiguredGFWProxy = true
	}

	addr := p.listenAddress(p.Config.Port)
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		p.mu.Unlock()
		return err
	}
	p.listener = ln
	p.running = true
	p.mu.Unlock()

	if ignoredConfiguredGFWProxy {
		p.addLog("Ignored configured GFW upstream proxy because the system proxy is unavailable or the upstream points to SmartProxy")
	}

	if p.onStatusChange != nil {
		p.onStatusChange(true)
	}

	if !p.zeroConfig {
		p.loadGFWList()
	}
	p.addLog("SOCKS5 Proxy started on " + addr)

	go p.acceptSOCKS(ln)
	return nil
}

func (p *ProxyServer) acceptSOCKS(ln net.Listener) {
	for {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		go p.handleConnection(conn)
	}
}

func (p *ProxyServer) IsRunning() bool {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.running
}

func (p *ProxyServer) Stop() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.listener != nil {
		p.listener.Close()
		p.listener = nil
	}
	p.running = false
	if p.onStatusChange != nil {
		p.onStatusChange(false)
	}
	p.addLog("Proxy server stopped")
}

func (p *ProxyServer) Restart() error {
	wasRunning := p.IsRunning()
	if wasRunning {
		p.addLog("Restarting proxy server")
		p.Stop()
		time.Sleep(100 * time.Millisecond)
	}

	if err := p.Start(); err != nil {
		return err
	}

	if wasRunning {
		p.addLog("Proxy server restarted")
	}

	return nil
}

func (p *ProxyServer) handleConnection(client net.Conn) {
	defer client.Close()
	buf := make([]byte, 256)
	if _, err := io.ReadFull(client, buf[:2]); err != nil || buf[0] != 0x05 {
		return
	}
	nmethods := int(buf[1])
	if _, err := io.ReadFull(client, buf[:nmethods]); err != nil {
		return
	}
	client.Write([]byte{0x05, 0x00})
	if _, err := io.ReadFull(client, buf[:4]); err != nil || buf[0] != 0x05 {
		return
	}
	var host string
	switch buf[3] {
	case 0x01:
		if _, err := io.ReadFull(client, buf[:4]); err != nil {
			return
		}
		host = net.IP(buf[:4]).String()
	case 0x03:
		if _, err := io.ReadFull(client, buf[:1]); err != nil {
			return
		}
		l := int(buf[0])
		if _, err := io.ReadFull(client, buf[:l]); err != nil {
			return
		}
		host = string(buf[:l])
	default:
		return
	}
	if _, err := io.ReadFull(client, buf[:2]); err != nil {
		return
	}
	port := int(buf[0])<<8 | int(buf[1])
	targetAddr := net.JoinHostPort(host, fmt.Sprintf("%d", port))

	defer p.forgetSession(client)
	remote, meter, err := p.proxyDial(client, "SOCKS5")(host, targetAddr)
	if err != nil {
		client.Write([]byte{0x05, 0x05, 0x00, 0x01, 0, 0, 0, 0, 0, 0})
		return
	}
	defer remote.Close()
	client.Write([]byte{0x05, 0x00, 0x00, 0x01, 0, 0, 0, 0, 0, 0})
	relayTunnel(client, client, remote, meter)
}

func relayTunnel(client net.Conn, reader io.Reader, remote net.Conn, meter *transferMeter) {
	var downstream io.Reader = remote
	if meter.reportTLS != nil {
		obs := &tlsObserver{report: meter.reportTLS, slowHello: meter.slowHello}
		reader = observedReader{reader, obs, true}
		downstream = observedReader{remote, obs, false}
	}
	var up, down int64
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		up, _ = io.Copy(countWriter{remote, &meter.uploaded}, reader)
		if tcp, ok := remote.(*net.TCPConn); ok {
			tcp.CloseWrite()
		}
	}()
	go func() {
		defer wg.Done()
		down, _ = io.Copy(countWriter{client, &meter.downloaded}, downstream)
		if tcp, ok := client.(*net.TCPConn); ok {
			tcp.CloseWrite()
		}
	}()
	wg.Wait()
	meter.finish(up, down)
}
