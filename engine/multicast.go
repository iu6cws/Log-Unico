package main

import (
	"fmt"
	"net"
	"strings"

	"golang.org/x/net/ipv4"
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

// joinAll entra nel gruppo su tutte le interfacce: chi trasmette può usare la rete o solo questo computer.
func joinAll(c *net.UDPConn, ip net.IP) int {
	p, n := ipv4.NewPacketConn(c), 0
	for _, i := range multicastIfaces() {
		if err := p.JoinGroup(&i, &net.UDPAddr{IP: ip}); err == nil || joinedAlready(err) {
			n++
		}
	}
	return n
}

// groupConn manda al gruppo. Se l'interfaccia predefinita rifiuta il multicast (nessuna rete, o rete
// non permessa) prova le altre, compresa quella interna: chi ascolta su questo computer riceve lo stesso.
type groupConn struct {
	*net.UDPConn
	p  *ipv4.PacketConn
	to *net.UDPAddr
}

func (g *groupConn) Write(b []byte) (int, error) {
	n, err := g.WriteToUDP(b, g.to)
	if err == nil {
		return n, nil
	}
	for _, i := range multicastIfaces() {
		if g.p.SetMulticastInterface(&i) != nil {
			continue
		}
		if n, e := g.WriteToUDP(b, g.to); e == nil {
			return n, nil // resta su questa interfaccia per i pacchetti seguenti
		}
	}
	return 0, err
}

// dialGroup prepara l'invio al gruppo. Resta nella rete locale (TTL 1) e arriva anche a questo computer.
func dialGroup(ip net.IP, port int) (net.Conn, error) {
	c, err := net.ListenUDP("udp4", &net.UDPAddr{})
	if err != nil {
		return nil, fmt.Errorf(tr("multicast %s:%d non raggiungibile", "multicast %s:%d is not reachable"), ip, port)
	}
	p := ipv4.NewPacketConn(c)
	p.SetMulticastTTL(1)
	p.SetMulticastLoopback(true)
	return &groupConn{c, p, &net.UDPAddr{IP: ip, Port: port}}, nil
}
