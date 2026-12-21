//go:build darwin && cgo

package main

/*
#include <arpa/inet.h>
#include <libproc.h>
#include <netinet/tcp_fsm.h>

typedef struct {
    struct in_addr local, remote;
    uint16_t lport, rport;
} sp_tcp_row;

// Filter in one native call per process. A descriptor may disappear or
// change type between the descriptor list and the socket query.
static int sp_tcp_rows(int pid, struct proc_fdinfo *fds, int n, sp_tcp_row *rows) {
    int count = 0;
    for (int i = 0; i < n; i++) {
        if (fds[i].proc_fdtype != PROX_FDTYPE_SOCKET) continue;
        struct socket_fdinfo s;
        if (proc_pidfdinfo(pid, fds[i].proc_fd, PROC_PIDFDSOCKETINFO,
                           &s, sizeof(s)) != sizeof(s)) continue;
        if (s.psi.soi_kind != SOCKINFO_TCP) continue;
        const struct tcp_sockinfo *tcp = &s.psi.soi_proto.pri_tcp;
        const struct in_sockinfo *ip = &tcp->tcpsi_ini;
        if (tcp->tcpsi_state != TCPS_ESTABLISHED || !(ip->insi_vflag & INI_IPV4)) continue;
        rows[count++] = (sp_tcp_row){
            ip->insi_laddr.ina_46.i46a_addr4, ip->insi_faddr.ina_46.i46a_addr4,
            ntohs(ip->insi_lport), ntohs(ip->insi_fport)
        };
    }
    return count;
}
*/
import "C"

import (
	"fmt"
	"net"
	"net/netip"
	"path/filepath"
	"unsafe"
)

const connectionMonitorSupported = true

func (p *ProxyServer) connectionSnapshot() ([]observedConnection, error) {
	var pids []C.int
	for size := 1024; ; size *= 2 {
		pids = make([]C.int, size)
		n, err := C.proc_listallpids(unsafe.Pointer(&pids[0]), C.int(size*C.sizeof_int))
		if n <= 0 {
			return nil, fmt.Errorf("list processes: %v", err)
		}
		if int(n) < size {
			pids = pids[:n]
			break
		}
	}
	names := make(map[uint32]string)
	var sockets []tcpOwner
	fds := make([]C.struct_proc_fdinfo, 128)
	rows := make([]C.sp_tcp_row, len(fds))
	for _, pid := range pids {
		if pid <= 0 {
			continue
		}
		var count int
		for {
			bytes := C.proc_pidinfo(pid, C.PROC_PIDLISTFDS, 0, unsafe.Pointer(&fds[0]), C.int(len(fds)*C.sizeof_struct_proc_fdinfo))
			count = int(bytes) / C.sizeof_struct_proc_fdinfo
			if count < len(fds) {
				break
			}
			fds = make([]C.struct_proc_fdinfo, len(fds)*2)
			rows = make([]C.sp_tcp_row, len(fds))
		}
		if count <= 0 {
			continue
		}
		n := C.sp_tcp_rows(pid, &fds[0], C.int(count), &rows[0])
		if n == 0 {
			continue
		}
		names[uint32(pid)] = processName(pid)
		// dup() can expose the same socket more than once in one process.
		seen := make(map[socketPair]bool)
		for _, r := range rows[:n] {
			pair := socketPair{darwinEndpoint(r.local, r.lport), darwinEndpoint(r.remote, r.rport)}
			if !seen[pair] {
				sockets = append(sockets, tcpOwner{pair, uint32(pid)})
				seen[pair] = true
			}
		}
	}
	return p.describeConnections(sockets, names, adapterNames()), nil
}

func darwinEndpoint(ip C.struct_in_addr, port C.uint16_t) netip.AddrPort {
	return netip.AddrPortFrom(netip.AddrFrom4(*(*[4]byte)(unsafe.Pointer(&ip))), uint16(port))
}

func processName(pid C.int) string {
	var buf [C.PROC_PIDPATHINFO_MAXSIZE]C.char
	ptr := unsafe.Pointer(&buf[0])
	if C.proc_pidpath(pid, ptr, C.uint32_t(len(buf))) > 0 {
		return filepath.Base(C.GoString(&buf[0]))
	}
	if C.proc_name(pid, ptr, C.uint32_t(len(buf))) > 0 {
		return C.GoString(&buf[0])
	}
	return ""
}

func adapterNames() map[netip.Addr]string {
	names := map[netip.Addr]string{}
	ifaces, _ := net.Interfaces()
	for _, iface := range ifaces {
		addrs, _ := iface.Addrs()
		for _, a := range addrs {
			ip, ok := a.(*net.IPNet)
			if !ok {
				continue
			}
			addr, ok := netip.AddrFromSlice(ip.IP.To4())
			if !ok {
				continue
			}
			if prior, exists := names[addr]; exists && prior != iface.Name {
				names[addr] = "Ambiguous"
			} else {
				names[addr] = iface.Name
			}
		}
	}
	return names
}
