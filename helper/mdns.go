package main

// Finds Apple TVs on the home network with one-off Bonjour questions. Asking from an ordinary
// port means nothing has to be installed and no firewall rule or admin rights are needed.

import (
	"encoding/binary"
	"net"
	"strings"
	"sync"
	"time"
)

const (
	svcPairing = "_remotepairing-manual-pairing._tcp.local." // an Apple TV showing "Remote App and Devices"
	svcPaired  = "_remotepairing._tcp.local."                // an Apple TV that is ready for a paired computer
)

type service struct {
	Name string
	IP   string
	Port int
	TXT  map[string][]string
}

func (s service) txt(k string) string {
	if v := s.TXT[strings.ToLower(k)]; len(v) > 0 {
		return v[0]
	}
	return ""
}

type dnsRecord struct {
	name   string
	typ    uint16
	target string
	port   int
	ip     net.IP
	txt    map[string][]string
}

func sendFrom(c *net.UDPConn, ip net.IP) {
	var a [4]byte
	copy(a[:], ip.To4())
	if r, err := c.SyscallConn(); err == nil {
		r.Control(func(fd uintptr) { multicastFrom(fd, a) })
	}
}

func dnsQuery(name string, typ uint16) []byte {
	b := []byte{0x4a, 0x78, 0, 0, 0, 1, 0, 0, 0, 0, 0, 0}
	for _, l := range dnsLabels(name) {
		b = append(append(b, byte(len(l))), l...)
	}
	return append(b, 0, byte(typ>>8), byte(typ), 0x80, 1) // 0x8001: please answer this computer directly
}

// dnsLabels splits a name on dots that aren't escaped ("Living Room\.1._x._tcp.local.").
func dnsLabels(name string) (out []string) {
	cur := []byte{}
	for i := 0; i < len(name); i++ {
		switch {
		case name[i] == '\\' && i+1 < len(name):
			i++
			cur = append(cur, name[i])
		case name[i] == '.':
			if len(cur) > 0 && len(cur) < 64 {
				out = append(out, string(cur))
			}
			cur = cur[:0]
		default:
			cur = append(cur, name[i])
		}
	}
	if len(cur) > 0 && len(cur) < 64 {
		out = append(out, string(cur))
	}
	return
}

func dnsName(b []byte, at int) (string, int, bool) {
	var sb strings.Builder
	next, hops := -1, 0
	for {
		if at >= len(b) {
			return "", 0, false
		}
		n := int(b[at])
		switch {
		case n == 0:
			if next < 0 {
				next = at + 1
			}
			return sb.String(), next, true
		case n&0xc0 == 0xc0:
			if at+1 >= len(b) || hops > 20 {
				return "", 0, false
			}
			if next < 0 {
				next = at + 2
			}
			at = (n&0x3f)<<8 | int(b[at+1])
			hops++
		case n > 63 || at+1+n > len(b):
			return "", 0, false
		default:
			l := strings.ReplaceAll(string(b[at+1:at+1+n]), `\`, `\\`)
			sb.WriteString(strings.ReplaceAll(l, ".", `\.`) + ".")
			at += 1 + n
		}
	}
}

func dnsParse(b []byte) (out []dnsRecord) {
	if len(b) < 12 {
		return nil
	}
	qd := int(binary.BigEndian.Uint16(b[4:]))
	rr := int(binary.BigEndian.Uint16(b[6:])) + int(binary.BigEndian.Uint16(b[8:])) + int(binary.BigEndian.Uint16(b[10:]))
	at, ok := 12, true
	for ; qd > 0; qd-- {
		if _, at, ok = dnsName(b, at); !ok {
			return nil
		}
		at += 4
	}
	for ; rr > 0; rr-- {
		var name string
		if name, at, ok = dnsName(b, at); !ok || at+10 > len(b) {
			return
		}
		r := dnsRecord{name: name, typ: binary.BigEndian.Uint16(b[at:])}
		n := int(binary.BigEndian.Uint16(b[at+8:]))
		at += 10
		if at+n > len(b) {
			return
		}
		d := b[at : at+n]
		switch r.typ {
		case 1, 28:
			r.ip = append(net.IP{}, d...)
		case 12:
			r.target, _, _ = dnsName(b, at)
		case 33:
			if n > 6 {
				r.port = int(binary.BigEndian.Uint16(d[4:]))
				r.target, _, _ = dnsName(b, at+6)
			}
		case 16:
			r.txt = map[string][]string{}
			for i := 0; i < n; {
				l := int(d[i])
				if i+1+l > n {
					break
				}
				k, v, _ := strings.Cut(string(d[i+1:i+1+l]), "=")
				r.txt[strings.ToLower(k)] = append(r.txt[strings.ToLower(k)], v)
				i += 1 + l
			}
		}
		out = append(out, r)
		at += n
	}
	return
}

// browse asks every network this computer is on, and follows up on answers that leave out the address.
func browse(svc string, wait time.Duration) []service {
	var mu sync.Mutex
	recs := []dnsRecord{}
	deadline := time.Now().Add(wait)
	ifs, _ := net.Interfaces()
	var wg sync.WaitGroup
	for _, ifc := range ifs {
		if ifc.Flags&net.FlagUp == 0 || ifc.Flags&net.FlagMulticast == 0 {
			continue
		}
		addrs, _ := ifc.Addrs()
		for _, a := range addrs {
			ipn, ok := a.(*net.IPNet)
			if !ok || ipn.IP.To4() == nil {
				continue
			}
			c, err := net.ListenUDP("udp4", &net.UDPAddr{IP: ipn.IP})
			if err != nil {
				continue
			}
			sendFrom(c, ipn.IP) // otherwise Windows and macOS may ask on the wrong network (a VPN, say)
			wg.Add(1)
			go func() {
				defer wg.Done()
				defer c.Close()
				dst := &net.UDPAddr{IP: net.IPv4(224, 0, 0, 251), Port: 5353}
				asked := map[string]bool{}
				ask := func(n string, t uint16) { c.WriteToUDP(dnsQuery(n, t), dst) }
				ask(svc, 12)
				again := time.Now().Add(700 * time.Millisecond)
				buf := make([]byte, 9000)
				for time.Now().Before(deadline) {
					if time.Now().After(again) {
						ask(svc, 12)
						again = time.Now().Add(1500 * time.Millisecond)
					}
					c.SetReadDeadline(time.Now().Add(200 * time.Millisecond))
					n, _, err := c.ReadFromUDP(buf)
					if err != nil {
						continue
					}
					got := dnsParse(buf[:n])
					mu.Lock()
					recs = append(recs, got...)
					all := append([]dnsRecord{}, recs...)
					mu.Unlock()
					for _, m := range missing(all, svc) {
						if k := m.name + string(rune(m.typ)); !asked[k] {
							asked[k] = true
							ask(m.name, m.typ)
						}
					}
				}
			}()
		}
	}
	wg.Wait()
	return assemble(recs, svc)
}

func missing(recs []dnsRecord, svc string) (out []dnsRecord) {
	have := map[string]bool{}
	for _, r := range recs {
		have[strings.ToLower(r.name)+string(rune(r.typ))] = true
	}
	need := func(n string, t uint16) {
		if !have[strings.ToLower(n)+string(rune(t))] {
			out = append(out, dnsRecord{name: n, typ: t})
		}
	}
	for _, r := range recs {
		if r.typ == 12 && strings.EqualFold(r.name, svc) {
			need(r.target, 33)
			need(r.target, 16)
		}
		if r.typ == 33 {
			need(r.target, 1)
		}
	}
	return
}

func assemble(recs []dnsRecord, svc string) (out []service) {
	seen := map[string]bool{}
	for _, p := range recs {
		if p.typ != 12 || !strings.EqualFold(p.name, svc) || seen[p.target] {
			continue
		}
		seen[p.target] = true
		s := service{TXT: map[string][]string{}}
		if l := dnsLabels(p.target); len(l) > 0 {
			s.Name = l[0]
		}
		host := ""
		for _, r := range recs {
			if !strings.EqualFold(r.name, p.target) {
				continue
			}
			if r.typ == 33 {
				s.Port, host = r.port, r.target
			}
			if r.typ == 16 {
				s.TXT = r.txt
			}
		}
		for _, r := range recs { // IPv4 first; a link-local IPv6 address wouldn't be usable on its own
			if !strings.EqualFold(r.name, host) || r.ip == nil {
				continue
			}
			if r.typ == 1 {
				s.IP = r.ip.String()
				break
			}
			if s.IP == "" && !r.ip.IsLinkLocalUnicast() {
				s.IP = r.ip.String()
			}
		}
		if s.IP != "" && s.Port > 0 {
			out = append(out, s)
		}
	}
	return
}
