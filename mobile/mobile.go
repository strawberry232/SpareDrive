package mobile

import (
	"errors"
	"net"
	"os"
	"strconv"
	"sync"
	"time"

	"github.com/miekg/dns"
	"golang.org/x/net/ipv4"

	"sparedrive/core"
)

type Thumbnailer interface {
	Generate(source string, destination string, video bool) bool
}

type Drive struct {
	engine    *core.Engine
	mu        sync.Mutex
	discovery *net.UDPConn
	closed    bool
}

func ExportBackup(directory, files string, descriptor int) error {
	file := os.NewFile(uintptr(descriptor), "backup")
	if file == nil {
		return os.ErrInvalid
	}
	return errors.Join(core.ExportBackupAt(directory, files, file), file.Close())
}

func RestoreBackup(directory string, descriptor int) error {
	file := os.NewFile(uintptr(descriptor), "backup")
	if file == nil {
		return os.ErrInvalid
	}
	defer file.Close()
	return core.RestoreBackup(directory, file)
}

func Start(directory, files, password string, trashDays int, thumbnailer Thumbnailer) (*Drive, error) {
	options := core.Options{
		Directory: directory, FilesDirectory: files, Password: password, TrashDays: trashDays,
		LANAddress: "0.0.0.0:9876", PublicAddress: "127.0.0.1:9877",
	}
	if thumbnailer != nil {
		options.Thumbnail = thumbnailer.Generate
	}
	engine, err := core.Start(options)
	if err != nil {
		return nil, err
	}
	return &Drive{engine: engine}, nil
}

func (d *Drive) Status() string                { return d.engine.StatusJSON() }
func (d *Drive) SetProtection(guard bool)      { d.engine.SetProtection(guard) }
func (d *Drive) SetPublicURL(url string)       { d.engine.SetPublicURL(url) }
func (d *Drive) SetFRPProxyKey(key string)     { d.engine.SetFRPProxyKey(key) }
func (d *Drive) NewOwnerCode() (string, error) { return d.engine.NewOwnerCode() }
func CheckDirectTLS(site, pem string) error    { return core.CheckDirectTLS(site, pem) }

func (d *Drive) StartDirect(ipv6 bool, port int, site, pem string) error {
	if port < 1024 || port > 65535 || port == 9876 || port == 9877 {
		return errors.New("直连端口应为 1024–65535，且不能使用 9876 或 9877")
	}
	network, host := "tcp4", "0.0.0.0"
	if ipv6 {
		network, host = "tcp6", "::"
	}
	_, err := d.engine.StartDirect(network, net.JoinHostPort(host, strconv.Itoa(port)), site, pem)
	return err
}

func (d *Drive) StopDirect() { d.engine.StopDirect() }
func (d *Drive) Drain()      { d.engine.Drain() }
func (d *Drive) Stop() {
	d.mu.Lock()
	d.closed = true
	if d.discovery != nil {
		d.discovery.Close()
		d.discovery = nil
	}
	d.mu.Unlock()
	d.engine.Stop()
}

func (d *Drive) Advertise(address string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed {
		return nil
	}
	if d.discovery != nil {
		d.discovery.Close()
		d.discovery = nil
	}
	if address == "" {
		return nil
	}
	ip := net.ParseIP(address).To4()
	if ip == nil || ip.IsLoopback() {
		return errors.New("没有可广播的局域网 IPv4")
	}
	iface, err := networkInterface(ip)
	if err != nil {
		return err
	}
	group := &net.UDPAddr{IP: net.IPv4(224, 0, 0, 251), Port: 5353}
	conn, err := net.ListenMulticastUDP("udp4", iface, group)
	if err != nil {
		return err
	}
	packet := ipv4.NewPacketConn(conn)
	if err := packet.SetMulticastInterface(iface); err != nil {
		conn.Close()
		return err
	}
	if err := packet.SetMulticastTTL(255); err != nil {
		conn.Close()
		return err
	}
	d.discovery = conn
	go multicast(conn, group, ip)
	return nil
}

func networkInterface(ip net.IP) (*net.Interface, error) {
	interfaces, err := net.Interfaces()
	if err != nil {
		return nil, err
	}
	for _, iface := range interfaces {
		if iface.Flags&net.FlagUp == 0 {
			continue
		}
		addresses, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, raw := range addresses {
			address, _, err := net.ParseCIDR(raw.String())
			if err == nil && ip.Equal(address) {
				return &iface, nil
			}
		}
	}
	return nil, errors.New("局域网网卡已断开")
}

func multicast(conn *net.UDPConn, group *net.UDPAddr, ip net.IP) {
	const host = core.LocalName + "."
	const port = 9876
	const service = "_http._tcp.local."
	const instance = "SpareDrive._http._tcp.local."
	header := func(name string, typ uint16, unique bool) dns.RR_Header {
		class := uint16(dns.ClassINET)
		if unique {
			class |= 1 << 15
		}
		return dns.RR_Header{Name: name, Rrtype: typ, Class: class, Ttl: 120}
	}
	a := &dns.A{Hdr: header(host, dns.TypeA, true), A: ip}
	ptr := &dns.PTR{Hdr: header(service, dns.TypePTR, false), Ptr: instance}
	srv := &dns.SRV{Hdr: header(instance, dns.TypeSRV, true), Port: port, Target: host}
	txt := &dns.TXT{Hdr: header(instance, dns.TypeTXT, true), Txt: []string{"path=/", "port=" + strconv.Itoa(port)}}
	send := func(to *net.UDPAddr, msg *dns.Msg) {
		if data, err := msg.Pack(); err == nil {
			conn.WriteToUDP(data, to)
		}
	}
	announcement := &dns.Msg{MsgHdr: dns.MsgHdr{Response: true, Authoritative: true}, Answer: []dns.RR{a, ptr, srv, txt}}
	send(group, announcement)
	buffer := make([]byte, 4096)
	for {
		n, from, err := conn.ReadFromUDP(buffer)
		if err != nil {
			return
		}
		var query dns.Msg
		if query.Unpack(buffer[:n]) != nil || query.Response {
			continue
		}
		reply := &dns.Msg{MsgHdr: dns.MsgHdr{Response: true, Authoritative: true}}
		to := group
		if from.Port != group.Port {
			to = from
			reply.Id = query.Id
			reply.Question = query.Question
		}
		for _, q := range query.Question {
			if q.Qclass&0x7fff != dns.ClassINET {
				continue
			}
			if q.Qclass&0x8000 != 0 {
				to = from
			}
			switch {
			case dns.CanonicalName(q.Name) == host && (q.Qtype == dns.TypeA || q.Qtype == dns.TypeANY):
				reply.Answer = append(reply.Answer, a)
			case dns.CanonicalName(q.Name) == service && (q.Qtype == dns.TypePTR || q.Qtype == dns.TypeANY):
				reply.Answer = append(reply.Answer, ptr)
				reply.Extra = append(reply.Extra, srv, txt, a)
			case dns.CanonicalName(q.Name) == dns.CanonicalName(instance):
				if q.Qtype == dns.TypeSRV || q.Qtype == dns.TypeANY {
					reply.Answer = append(reply.Answer, srv)
					reply.Extra = append(reply.Extra, a)
				}
				if q.Qtype == dns.TypeTXT || q.Qtype == dns.TypeANY {
					reply.Answer = append(reply.Answer, txt)
				}
			}
		}
		if len(reply.Answer) != 0 {
			conn.SetWriteDeadline(time.Now().Add(time.Second))
			send(to, reply)
		}
	}
}
