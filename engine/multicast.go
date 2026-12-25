package main

import (
	"errors"
	"fmt"
	"net"
	"os"
	"strings"
	"syscall"

	"golang.org/x/net/ipv4"
	"golang.org/x/sys/unix"
)

// Gruppo e porta usati da WSJT-X, Aurora e simili quando più programmi ascoltano insieme.
const (
	defGroup = "224.0.0.1"
	defPort  = 2237
)

func groupIP(s string) net.IP {
	if ip := net.ParseIP(strings.TrimSpace(s)).To4(); ip != nil && ip.IsMulticast() {
		return ip
	}
	return nil
}

func multicastIfaces() []net.Interface {
	all, _ := net.Interfaces()
	var out []net.Interface
	for _, i := range all {
		if i.Flags&net.FlagUp != 0 && (i.Flags&net.FlagMulticast != 0 || i.Flags&net.FlagLoopback != 0) {
			out = append(out, i)
		}
	}
	return out
}

// joinAll entra nel gruppo su tutte le interfacce: chi trasmette può usare la rete o solo questo Mac.
func joinAll(c *net.UDPConn, ip net.IP) int {
	p, n := ipv4.NewPacketConn(c), 0
	for _, i := range multicastIfaces() {
		if err := p.JoinGroup(&i, &net.UDPAddr{IP: ip}); err == nil || errors.Is(err, syscall.EADDRINUSE) {
			n++
		}
	}
	return n
}

// listenGroup apre la porta in condivisione. Si lega all'indirizzo del gruppo e non a tutti gli
// indirizzi: così non toglie a MacLoggerDX i pacchetti diretti alla stessa porta.
func listenGroup(ip net.IP, port int) (*net.UDPConn, error) {
	fd, err := unix.Socket(unix.AF_INET, unix.SOCK_DGRAM, 0)
	if err != nil {
		return nil, err
	}
	unix.CloseOnExec(fd)
	unix.SetsockoptInt(fd, unix.SOL_SOCKET, unix.SO_REUSEADDR, 1)
	unix.SetsockoptInt(fd, unix.SOL_SOCKET, unix.SO_REUSEPORT, 1)
	if err := unix.Bind(fd, &unix.SockaddrInet4{Port: port, Addr: [4]byte(ip)}); err != nil {
		unix.Close(fd)
		return nil, fmt.Errorf("la porta UDP %d è usata da un programma che non la condivide", port)
	}
	f := os.NewFile(uintptr(fd), "udp")
	defer f.Close()
	pc, err := net.FilePacketConn(f)
	if err != nil {
		return nil, err
	}
	c := pc.(*net.UDPConn)
	if joinAll(c, ip) == 0 {
		c.Close()
		return nil, fmt.Errorf("non riesco a entrare nel gruppo multicast %s", ip)
	}
	return c, nil
}

// dialGroup prepara l'invio al gruppo. Resta nella rete locale (TTL 1) e arriva anche a questo Mac.
func dialGroup(ip net.IP, port int) (net.Conn, error) {
	c, err := net.DialUDP("udp4", nil, &net.UDPAddr{IP: ip, Port: port})
	if err != nil { // senza rete: solo questo Mac
		c, err = net.DialUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)}, &net.UDPAddr{IP: ip, Port: port})
		if err != nil {
			return nil, fmt.Errorf("multicast %s:%d non raggiungibile", ip, port)
		}
	}
	p := ipv4.NewPacketConn(c)
	p.SetMulticastTTL(1)
	p.SetMulticastLoopback(true)
	return c, nil
}
