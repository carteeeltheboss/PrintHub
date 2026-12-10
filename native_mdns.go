package main

import (
	"context"
	"fmt"
	"log"
	"net"
	"net/netip"
	"strconv"
	"strings"

	"github.com/miekg/dns"
	"golang.org/x/net/ipv4"
)

const ippService = "_ipp._tcp.local."
const universalIPP = "_universal._sub." + ippService
const everywhereIPP = "_print._sub." + ippService
const discoveryHostname = nativeHostname + "."

var mdnsGroup = &net.UDPAddr{IP: net.IPv4(224, 0, 0, 251), Port: 5353}

type printAnnouncement struct {
	instance       string
	ptr            map[string]dns.RR
	srv, txt, addr dns.RR
}

func makePrintAnnouncement(ip netip.Addr, port int, uuid string) printAnnouncement {
	instance := "PrintHub-HP1018." + ippService
	header := func(name string, kind uint16, ttl uint32, flush bool) dns.RR_Header {
		class := uint16(dns.ClassINET)
		if flush {
			class |= 0x8000
		}
		return dns.RR_Header{Name: name, Rrtype: kind, Class: class, Ttl: ttl}
	}
	records := printAnnouncement{
		instance: instance, ptr: map[string]dns.RR{},
		srv: &dns.SRV{Hdr: header(instance, dns.TypeSRV, 120, true), Port: uint16(port), Target: discoveryHostname},
		txt: &dns.TXT{Hdr: header(instance, dns.TypeTXT, 4500, true), Txt: []string{
			"txtvers=1", "qtotal=1", "rp=ipp/print", "ty=" + nativeName, "product=(HP LaserJet 1018)",
			"adminurl=http://" + net.JoinHostPort(ip.String(), strconv.Itoa(port)) + "/",
			"pdl=" + urfFormat + "," + pwgFormat, "URF=V1.4,W8,SRGB24,RS300,CP1,PQ3-4-5",
			"Color=F", "Duplex=F", "Copies=T", "kind=document", "UUID=" + uuid,
		}},
		addr: &dns.A{Hdr: header(discoveryHostname, dns.TypeA, 120, true), A: net.IP(ip.AsSlice())},
	}
	for _, name := range []string{ippService, universalIPP, everywhereIPP} {
		records.ptr[name] = &dns.PTR{Hdr: header(name, dns.TypePTR, 4500, false), Ptr: instance}
	}
	return records
}

func (a printAnnouncement) response(query *dns.Msg, legacy bool) (*dns.Msg, bool) {
	reply := &dns.Msg{MsgHdr: dns.MsgHdr{Response: true, Authoritative: true}, Compress: true}
	seen := map[dns.RR]bool{}
	add := func(list *[]dns.RR, records ...dns.RR) {
		for _, rr := range records {
			if !seen[rr] {
				*list = append(*list, rr)
				seen[rr] = true
			}
		}
	}
	unicast := legacy
	if legacy {
		reply.Id = query.Id
		reply.Question = query.Question
	}
	for _, question := range query.Question {
		if question.Qclass&0x7fff != dns.ClassINET {
			continue
		}
		name := strings.ToLower(question.Name)
		kind := question.Qtype
		unicast = unicast || question.Qclass&0x8000 != 0
		if rr := a.ptr[name]; rr != nil && (kind == dns.TypePTR || kind == dns.TypeANY) {
			add(&reply.Answer, rr)
			add(&reply.Extra, a.srv, a.txt, a.addr)
		}
		if name == strings.ToLower(a.instance) {
			if kind == dns.TypeSRV || kind == dns.TypeANY {
				add(&reply.Answer, a.srv)
				add(&reply.Extra, a.addr)
			}
			if kind == dns.TypeTXT || kind == dns.TypeANY {
				add(&reply.Answer, a.txt)
			}
		}
		if name == discoveryHostname && (kind == dns.TypeA || kind == dns.TypeANY) {
			add(&reply.Answer, a.addr)
		}
		if name == "_services._dns-sd._udp.local." && (kind == dns.TypePTR || kind == dns.TypeANY) {
			reply.Answer = append(reply.Answer, &dns.PTR{Hdr: dns.RR_Header{Name: name, Rrtype: dns.TypePTR, Class: dns.ClassINET, Ttl: 4500}, Ptr: ippService})
		}
	}
	return reply, unicast
}

func lanInterface(ip netip.Addr) (*net.Interface, error) {
	interfaces, err := net.Interfaces()
	if err != nil {
		return nil, err
	}
	for _, iface := range interfaces {
		if iface.Flags&net.FlagUp == 0 {
			continue
		}
		addresses, _ := iface.Addrs()
		for _, a := range addresses {
			prefix, err := netip.ParsePrefix(a.String())
			if err == nil && prefix.Addr().Unmap() == ip.Unmap() {
				return &iface, nil
			}
		}
	}
	return nil, fmt.Errorf("no interface owns %s", ip)
}

func startPrintDiscovery(ctx context.Context, b *NokiaBackend, uuid string) error {
	host, portText, err := net.SplitHostPort(b.address)
	if err != nil {
		return err
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		return err
	}
	ip, err := netip.ParseAddr(host)
	if err != nil {
		return err
	}
	lan, err := netip.ParsePrefix(b.lan)
	if err != nil {
		return err
	}
	iface, err := lanInterface(ip)
	if err != nil {
		return err
	}
	conn, err := net.ListenMulticastUDP("udp4", iface, mdnsGroup)
	if err != nil {
		return err
	}
	socket := ipv4.NewPacketConn(conn)
	if err = socket.SetMulticastInterface(iface); err != nil {
		conn.Close()
		return err
	}
	if err = socket.SetMulticastTTL(255); err != nil {
		conn.Close()
		return err
	}
	if err = socket.SetMulticastLoopback(true); err != nil {
		conn.Close()
		return err
	}
	announcement := makePrintAnnouncement(ip, port, uuid)
	send := func(message *dns.Msg, dst *net.UDPAddr) {
		data, err := message.Pack()
		if err == nil && len(data) <= 1400 {
			_, _ = conn.WriteToUDP(data, dst)
		}
	}
	go func() {
		defer conn.Close()
		go func() { <-ctx.Done(); conn.Close() }()
		welcome := &dns.Msg{MsgHdr: dns.MsgHdr{Response: true, Authoritative: true}, Compress: true}
		for _, name := range []string{ippService, universalIPP, everywhereIPP} {
			welcome.Answer = append(welcome.Answer, announcement.ptr[name])
		}
		welcome.Answer = append(welcome.Answer, announcement.srv, announcement.txt, announcement.addr)
		send(welcome, mdnsGroup)
		buf := make([]byte, 9000)
		for {
			n, from, err := conn.ReadFromUDP(buf)
			if err != nil {
				if ctx.Err() == nil {
					log.Printf("Print discovery stopped: %v", err)
				}
				return
			}
			peer, ok := netip.AddrFromSlice(from.IP)
			if !ok || !lan.Contains(peer.Unmap()) {
				continue
			}
			var query dns.Msg
			if query.Unpack(buf[:n]) != nil || query.Response || len(query.Question) > 20 {
				continue
			}
			reply, unicast := announcement.response(&query, from.Port != 5353)
			if len(reply.Answer) == 0 {
				continue
			}
			dest := mdnsGroup
			if unicast {
				dest = from
			}
			send(reply, dest)
		}
	}()
	return nil
}
