package server

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"
)

func isDLNALANAddress(ip netip.Addr) bool {
	if !ip.IsValid() || ip.Zone() != "" {
		return false
	}
	ip = ip.Unmap()
	if ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified() {
		return false
	}
	return ip.IsPrivate()
}

func validateDLNAURL(raw string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
		return nil, errors.New("provide a valid LAN http(s) DLNA device URL without embedded credentials")
	}
	return u, nil
}

func (s *Server) dlnaDialContext(ctx context.Context, network, address string) (net.Conn, error) {
	if s.castDialer != nil {
		return s.castDialer(ctx, network, address)
	}
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	h := strings.Trim(strings.TrimRight(strings.ToLower(strings.TrimSpace(host)), "."), "[]")
	if h == "" || h == "localhost" || strings.HasSuffix(h, ".localhost") {
		return nil, errors.New("DLNA destination must be a private LAN device")
	}
	var ips []netip.Addr
	if ip, parseErr := netip.ParseAddr(h); parseErr == nil {
		ips = []netip.Addr{ip}
	} else {
		ips, err = net.DefaultResolver.LookupNetIP(ctx, "ip", h)
		if err != nil {
			return nil, err
		}
	}
	if len(ips) == 0 {
		return nil, errors.New("no LAN address resolved for DLNA device")
	}
	for _, ip := range ips {
		if !isDLNALANAddress(ip) {
			return nil, errors.New("DLNA destination must resolve exclusively to a private LAN address (loopback, cloud metadata, and public hosts are blocked)")
		}
	}
	dialer := &net.Dialer{Timeout: 3 * time.Second}
	var last error = errors.New("unable to dial DLNA device")
	for _, ip := range ips {
		conn, dialErr := dialer.DialContext(ctx, network, net.JoinHostPort(ip.Unmap().String(), port))
		if dialErr == nil {
			return conn, nil
		}
		last = dialErr
	}
	return nil, last
}

func (s *Server) dlnaHTTPClient(timeout time.Duration) (*http.Client, *http.Transport) {
	transport := &http.Transport{
		DialContext:           s.dlnaDialContext,
		TLSHandshakeTimeout:   5 * time.Second,
		ResponseHeaderTimeout: timeout,
		DisableKeepAlives:     true,
	}
	return &http.Client{
		Timeout:   timeout,
		Transport: transport,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}, transport
}

type castDevice struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Location     string `json:"location"`
	ControlURL   string `json:"controlUrl"`
	Manufacturer string `json:"manufacturer,omitempty"`
	Manual       bool   `json:"manual,omitempty"`
}

type upnpDeviceDesc struct {
	Device upnpDeviceXML `xml:"device"`
}

type upnpDeviceXML struct {
	FriendlyName string           `xml:"friendlyName"`
	Manufacturer string           `xml:"manufacturer"`
	UDN          string           `xml:"UDN"`
	Services     []upnpServiceXML `xml:"serviceList>service"`
	Devices      []upnpDeviceXML  `xml:"deviceList>device"`
}

type upnpServiceXML struct {
	ServiceType string `xml:"serviceType"`
	ControlURL  string `xml:"controlURL"`
}

func findAVTransportControlURL(dev upnpDeviceXML) string {
	for _, svc := range dev.Services {
		if strings.Contains(svc.ServiceType, "AVTransport") && strings.TrimSpace(svc.ControlURL) != "" {
			return strings.TrimSpace(svc.ControlURL)
		}
	}
	for _, child := range dev.Devices {
		if found := findAVTransportControlURL(child); found != "" {
			return found
		}
	}
	return ""
}

func parseUPnPDeviceDescription(location string, raw []byte) (castDevice, error) {
	var desc upnpDeviceDesc
	if err := xml.Unmarshal(raw, &desc); err != nil {
		return castDevice{}, err
	}
	ctrl := findAVTransportControlURL(desc.Device)
	if ctrl == "" {
		return castDevice{}, errors.New("device does not expose UPnP AVTransport service")
	}
	base, err := url.Parse(location)
	if err != nil {
		return castDevice{}, err
	}
	rel, err := url.Parse(ctrl)
	if err != nil {
		return castDevice{}, err
	}
	resolvedURL := base.ResolveReference(rel)
	if resolvedURL.User != nil || !strings.EqualFold(resolvedURL.Scheme, base.Scheme) ||
		!strings.EqualFold(resolvedURL.Hostname(), base.Hostname()) {
		return castDevice{}, errors.New("DLNA controlURL must share the same scheme and host as the device description")
	}
	resolved := resolvedURL.String()
	id := strings.TrimSpace(desc.Device.UDN)
	if id == "" {
		id = location
	}
	name := strings.TrimSpace(desc.Device.FriendlyName)
	if name == "" {
		name = base.Host
	}
	return castDevice{
		ID:           id,
		Name:         name,
		Location:     location,
		ControlURL:   resolved,
		Manufacturer: strings.TrimSpace(desc.Device.Manufacturer),
	}, nil
}

func parseSSDPLocation(packet string) string {
	for _, line := range strings.Split(packet, "\n") {
		k, v, ok := strings.Cut(strings.TrimSpace(line), ":")
		if ok && strings.EqualFold(strings.TrimSpace(k), "LOCATION") {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func (s *Server) discoverDLNADevices(ctx context.Context, timeout time.Duration) []castDevice {
	if timeout <= 0 {
		timeout = 1500 * time.Millisecond
	}
	conn, err := net.ListenPacket("udp4", ":0")
	if err != nil {
		return nil
	}
	defer conn.Close()

	dst, err := net.ResolveUDPAddr("udp4", "239.255.255.250:1900")
	if err != nil {
		return nil
	}
	searchReq := strings.Join([]string{
		"M-SEARCH * HTTP/1.1",
		"HOST: 239.255.255.250:1900",
		`MAN: "ssdp:discover"`,
		"MX: 1",
		"ST: urn:schemas-upnp-org:device:MediaRenderer:1",
		"",
		"",
	}, "\r\n")
	_, _ = conn.WriteTo([]byte(searchReq), dst)

	deadline := time.Now().Add(timeout)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	_ = conn.SetReadDeadline(deadline)

	locations := make(map[string]struct{})
	buf := make([]byte, 4096)
	for {
		n, _, err := conn.ReadFrom(buf)
		if err != nil {
			break
		}
		if loc := parseSSDPLocation(string(buf[:n])); loc != "" {
			if _, validErr := validateDLNAURL(loc); validErr == nil && len(locations) < 32 {
				locations[loc] = struct{}{}
			}
		}
	}

	client, transport := s.dlnaHTTPClient(2 * time.Second)
	defer transport.CloseIdleConnections()
	devices := make([]castDevice, 0, len(locations))
	for loc := range locations {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, loc, nil)
		if err != nil {
			continue
		}
		resp, err := client.Do(req)
		if err != nil {
			continue
		}
		data, _ := io.ReadAll(io.LimitReader(resp.Body, 256<<10))
		resp.Body.Close()
		if dev, err := parseUPnPDeviceDescription(loc, data); err == nil {
			devices = append(devices, dev)
		}
	}
	return devices
}

func buildAVTransportSOAP(action, bodyInner string) []byte {
	return []byte(fmt.Sprintf(`<?xml version="1.0" encoding="utf-8"?>
<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/" s:encodingStyle="http://schemas.xmlsoap.org/soap/encoding/">
  <s:Body>
    <u:%s xmlns:u="urn:schemas-upnp-org:service:AVTransport:1">%s</u:%s>
  </s:Body>
</s:Envelope>`, action, bodyInner, action))
}

func buildDIDLLiteMetadata(title, streamURL, mimeType string) string {
	if mimeType == "" {
		mimeType = "video/mp4"
	}
	return fmt.Sprintf(`<DIDL-Lite xmlns="urn:schemas-upnp-org:metadata-1-0/DIDL-Lite/" xmlns:dc="http://purl.org/dc/elements/1.1/" xmlns:upnp="urn:schemas-upnp-org:metadata-1-0/upnp/"><item id="0" parentID="-1" restricted="1"><dc:title>%s</dc:title><upnp:class>object.item.videoItem</upnp:class><res protocolInfo="http-get:*:%s:*">%s</res></item></DIDL-Lite>`,
		html.EscapeString(title), html.EscapeString(mimeType), html.EscapeString(streamURL))
}

func (s *Server) sendAVTransportAction(ctx context.Context, controlURL, action, bodyInner string) ([]byte, error) {
	if _, err := validateDLNAURL(controlURL); err != nil {
		return nil, err
	}
	payload := buildAVTransportSOAP(action, bodyInner)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, controlURL, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", `text/xml; charset="utf-8"`)
	req.Header.Set("SOAPAction", fmt.Sprintf(`"urn:schemas-upnp-org:service:AVTransport:1#%s"`, action))
	client, transport := s.dlnaHTTPClient(5 * time.Second)
	defer transport.CloseIdleConnections()
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 128<<10))
	if resp.StatusCode >= 400 {
		return data, fmt.Errorf("DLNA %s failed (%d)", action, resp.StatusCode)
	}
	return data, nil
}

func formatDLNATime(seconds int) string {
	if seconds < 0 {
		seconds = 0
	}
	h := seconds / 3600
	m := (seconds % 3600) / 60
	sec := seconds % 60
	return fmt.Sprintf("%02d:%02d:%02d", h, m, sec)
}

func (s *Server) serveCastAPI(w http.ResponseWriter, r *http.Request, sub string) {
	switch sub {
	case "devices":
		switch r.Method {
		case http.MethodGet:
			discovered := s.discoverDLNADevices(r.Context(), 1200*time.Millisecond)
			s.castMu.Lock()
			if s.castDevices == nil {
				s.castDevices = make(map[string]castDevice)
			}
			for _, dev := range discovered {
				s.castDevices[dev.ID] = dev
			}
			all := make([]castDevice, 0, len(s.castDevices))
			for _, dev := range s.castDevices {
				all = append(all, dev)
			}
			s.castMu.Unlock()
			writeJSON(w, map[string]any{"devices": all})
		case http.MethodPost:
			if !s.enforceAdminProfile(w, r) {
				return
			}
			var req struct {
				Location string `json:"location"`
			}
			if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&req); err != nil {
				http.Error(w, "Invalid JSON payload", http.StatusBadRequest)
				return
			}
			loc := strings.TrimSpace(req.Location)
			if _, err := validateDLNAURL(loc); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			client, transport := s.dlnaHTTPClient(3 * time.Second)
			defer transport.CloseIdleConnections()
			descReq, err := http.NewRequestWithContext(r.Context(), http.MethodGet, loc, nil)
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			resp, err := client.Do(descReq)
			if err != nil {
				http.Error(w, "Failed to reach DLNA device: "+err.Error(), http.StatusBadGateway)
				return
			}
			data, _ := io.ReadAll(io.LimitReader(resp.Body, 256<<10))
			resp.Body.Close()
			dev, err := parseUPnPDeviceDescription(loc, data)
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			dev.Manual = true
			s.castMu.Lock()
			if s.castDevices == nil {
				s.castDevices = make(map[string]castDevice)
			}
			s.castDevices[dev.ID] = dev
			s.castMu.Unlock()
			writeJSON(w, map[string]any{"device": dev})
		default:
			methodError(w, "GET, POST")
		}
	case "play":
		if r.Method != http.MethodPost {
			methodError(w, "POST")
			return
		}
		if !s.enforceAdminProfile(w, r) {
			return
		}
		var req struct {
			DeviceID     string `json:"deviceId"`
			ItemID       string `json:"itemId"`
			BaseURL      string `json:"baseUrl"`
			StartSeconds int    `json:"startSeconds"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 32<<10)).Decode(&req); err != nil {
			http.Error(w, "Invalid cast play payload", http.StatusBadRequest)
			return
		}
		s.castMu.Lock()
		dev, ok := s.castDevices[strings.TrimSpace(req.DeviceID)]
		s.castMu.Unlock()
		if !ok {
			http.Error(w, "Cast device not found; scan devices first", http.StatusNotFound)
			return
		}
		base := strings.TrimRight(strings.TrimSpace(req.BaseURL), "/")
		if base != "" {
			bu, err := url.Parse(base)
			if err != nil || (bu.Scheme != "http" && bu.Scheme != "https") || bu.Host == "" ||
				bu.User != nil || (bu.Path != "" && bu.Path != "/") || bu.RawQuery != "" || bu.Fragment != "" {
				http.Error(w, "Invalid baseUrl", http.StatusBadRequest)
				return
			}
			sameAsRequest := strings.EqualFold(bu.Host, r.Host)
			if !sameAsRequest {
				parsedIP, ipErr := netip.ParseAddr(strings.Trim(bu.Hostname(), "[]"))
				if ipErr != nil || !isDLNALANAddress(parsedIP) {
					http.Error(w, "baseUrl must match this server host or a private LAN IP address", http.StatusBadRequest)
					return
				}
			}
			base = strings.ToLower(bu.Scheme) + "://" + bu.Host
		} else {
			base = s.requestOriginBaseURL(r)
		}
		link, err := s.createMediaShareLink(req.ItemID, int64(signedMediaCastTTL.Seconds()), 0)
		if err != nil {
			http.Error(w, "Failed to prepare stream for casting: "+err.Error(), http.StatusBadRequest)
			return
		}
		streamURL := base + "/api/share/" + link.Token + "/stream"
		meta := buildDIDLLiteMetadata(link.Title, streamURL, "video/mp4")
		setBody := fmt.Sprintf("<InstanceID>0</InstanceID><CurrentURI>%s</CurrentURI><CurrentURIMetaData>%s</CurrentURIMetaData>",
			html.EscapeString(streamURL), html.EscapeString(meta))
		if _, err := s.sendAVTransportAction(r.Context(), dev.ControlURL, "SetAVTransportURI", setBody); err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		if _, err := s.sendAVTransportAction(r.Context(), dev.ControlURL, "Play", "<InstanceID>0</InstanceID><Speed>1</Speed>"); err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		if req.StartSeconds > 2 {
			seekBody := fmt.Sprintf("<InstanceID>0</InstanceID><Unit>REL_TIME</Unit><Target>%s</Target>", formatDLNATime(req.StartSeconds))
			_, _ = s.sendAVTransportAction(r.Context(), dev.ControlURL, "Seek", seekBody)
		}
		writeJSON(w, map[string]any{"ok": true, "device": dev.Name, "title": link.Title, "streamUrl": streamURL})
	case "control":
		if r.Method != http.MethodPost {
			methodError(w, "POST")
			return
		}
		if !s.enforceAdminProfile(w, r) {
			return
		}
		var req struct {
			DeviceID string `json:"deviceId"`
			Action   string `json:"action"` // play | pause | stop | seek
			Seconds  int    `json:"seconds"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&req); err != nil {
			http.Error(w, "Invalid payload", http.StatusBadRequest)
			return
		}
		s.castMu.Lock()
		dev, ok := s.castDevices[strings.TrimSpace(req.DeviceID)]
		s.castMu.Unlock()
		if !ok {
			http.NotFound(w, r)
			return
		}
		var err error
		switch strings.ToLower(strings.TrimSpace(req.Action)) {
		case "play":
			_, err = s.sendAVTransportAction(r.Context(), dev.ControlURL, "Play", "<InstanceID>0</InstanceID><Speed>1</Speed>")
		case "pause":
			_, err = s.sendAVTransportAction(r.Context(), dev.ControlURL, "Pause", "<InstanceID>0</InstanceID>")
		case "stop":
			_, err = s.sendAVTransportAction(r.Context(), dev.ControlURL, "Stop", "<InstanceID>0</InstanceID>")
		case "seek":
			body := fmt.Sprintf("<InstanceID>0</InstanceID><Unit>REL_TIME</Unit><Target>%s</Target>", formatDLNATime(req.Seconds))
			_, err = s.sendAVTransportAction(r.Context(), dev.ControlURL, "Seek", body)
		default:
			http.Error(w, "Unsupported cast action", http.StatusBadRequest)
			return
		}
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		writeJSON(w, map[string]any{"ok": true})
	default:
		http.NotFound(w, r)
	}
}
