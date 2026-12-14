package server

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

type fleetNode struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	BaseURL  string `json:"baseUrl"`
	Username string `json:"username,omitempty"`
	Password string `json:"password,omitempty"`
}

type publicFleetNode struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	BaseURL  string `json:"baseUrl"`
	Username string `json:"username,omitempty"`
	HasAuth  bool   `json:"hasAuth"`
}

func (n fleetNode) toPublic() publicFleetNode {
	return publicFleetNode{
		ID:       n.ID,
		Name:     n.Name,
		BaseURL:  n.BaseURL,
		Username: n.Username,
		HasAuth:  n.Username != "" || n.Password != "",
	}
}

func (s *Server) fleetFilePath() string {
	dir := stateDirectory(s.ConfigPath)
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, "fleet-nodes.json")
}

func (s *Server) ensureFleetLoadedLocked() {
	if s.fleetLoaded {
		return
	}
	s.fleetLoaded = true
	s.fleetNodes = make(map[string]fleetNode)
	p := s.fleetFilePath()
	if p == "" {
		return
	}
	if data, err := os.ReadFile(p); err == nil {
		var list []fleetNode
		if json.Unmarshal(data, &list) == nil {
			for _, n := range list {
				if n.ID != "" && n.BaseURL != "" {
					s.fleetNodes[n.ID] = n
				}
			}
		}
	}
}

func (s *Server) saveFleetLocked() error {
	p := s.fleetFilePath()
	if p == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	list := make([]fleetNode, 0, len(s.fleetNodes))
	for _, n := range s.fleetNodes {
		list = append(list, n)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Name < list[j].Name })
	data, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomicStateFile(p, data)
}

func (n fleetNode) newRequest(ctx context.Context, method, path string, body io.Reader) (*http.Request, error) {
	u := strings.TrimRight(n.BaseURL, "/") + path
	req, err := http.NewRequestWithContext(ctx, method, u, body)
	if err != nil {
		return nil, err
	}
	if n.Username != "" || n.Password != "" {
		req.SetBasicAuth(n.Username, n.Password)
	}
	return req, nil
}

func (s *Server) serveFleetAPI(w http.ResponseWriter, r *http.Request, sub string) {
	switch {
	case sub == "nodes":
		switch r.Method {
		case http.MethodGet:
			s.fleetMu.Lock()
			s.ensureFleetLoadedLocked()
			list := make([]publicFleetNode, 0, len(s.fleetNodes))
			for _, n := range s.fleetNodes {
				list = append(list, n.toPublic())
			}
			s.fleetMu.Unlock()
			sort.Slice(list, func(i, j int) bool { return list[i].Name < list[j].Name })
			writeJSON(w, map[string]any{"nodes": list})
		case http.MethodPost:
			if !s.enforceAdminProfile(w, r) {
				return
			}
			var req fleetNode
			if err := json.NewDecoder(io.LimitReader(r.Body, 32<<10)).Decode(&req); err != nil {
				http.Error(w, "Invalid node payload", http.StatusBadRequest)
				return
			}
			u, err := url.Parse(strings.TrimSpace(req.BaseURL))
			if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
				http.Error(w, "Provide a valid http(s) peer node baseUrl", http.StatusBadRequest)
				return
			}
			req.BaseURL = strings.TrimRight(u.String(), "/")
			req.Name = strings.TrimSpace(req.Name)
			if req.Name == "" {
				req.Name = u.Host
			}
			if req.ID == "" {
				buf := make([]byte, 6)
				_, _ = rand.Read(buf)
				req.ID = "node_" + hex.EncodeToString(buf)
			}
			s.fleetMu.Lock()
			s.ensureFleetLoadedLocked()
			if existing, ok := s.fleetNodes[req.ID]; ok && req.Password == "" {
				req.Password = existing.Password
			}
			s.fleetNodes[req.ID] = req
			err = s.saveFleetLocked()
			s.fleetMu.Unlock()
			if err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			s.recordAudit(r, "fleet_node_save", map[string]any{"nodeId": req.ID, "name": req.Name})
			writeJSON(w, map[string]any{"node": req.toPublic()})
		default:
			methodError(w, "GET, POST")
		}
	case strings.HasPrefix(sub, "nodes/") && strings.Contains(sub, "/stream/"):
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			methodError(w, "GET, HEAD")
			return
		}
		rest := strings.TrimPrefix(sub, "nodes/")
		nodeID, itemID, ok := strings.Cut(rest, "/stream/")
		if !ok || nodeID == "" || itemID == "" || strings.ContainsAny(itemID, `/\.`) {
			http.NotFound(w, r)
			return
		}
		s.fleetMu.Lock()
		s.ensureFleetLoadedLocked()
		node, exists := s.fleetNodes[nodeID]
		s.fleetMu.Unlock()
		if !exists {
			http.NotFound(w, r)
			return
		}
		req, err := node.newRequest(r.Context(), r.Method, "/api/media-library/"+url.PathEscape(itemID)+"/content", nil)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		if rng := r.Header.Get("Range"); rng != "" {
			req.Header.Set("Range", rng)
		}
		transport := &http.Transport{DisableKeepAlives: true}
		defer transport.CloseIdleConnections()
		client := &http.Client{Transport: transport}
		resp, err := client.Do(req)
		if err != nil {
			http.Error(w, "Peer stream unreachable: "+err.Error(), http.StatusBadGateway)
			return
		}
		defer resp.Body.Close()
		_ = http.NewResponseController(w).SetWriteDeadline(time.Time{})
		for _, hdr := range []string{"Content-Type", "Content-Length", "Content-Range", "Accept-Ranges", "ETag"} {
			if v := resp.Header.Get(hdr); v != "" {
				w.Header().Set(hdr, v)
			}
		}
		w.WriteHeader(resp.StatusCode)
		if r.Method != http.MethodHead {
			_, _ = io.Copy(w, resp.Body)
		}
	case strings.HasPrefix(sub, "nodes/"):
		if r.Method != http.MethodDelete {
			methodError(w, "DELETE")
			return
		}
		if !s.enforceAdminProfile(w, r) {
			return
		}
		id := strings.Trim(strings.TrimPrefix(sub, "nodes/"), "/")
		s.fleetMu.Lock()
		s.ensureFleetLoadedLocked()
		if _, ok := s.fleetNodes[id]; !ok {
			s.fleetMu.Unlock()
			http.NotFound(w, r)
			return
		}
		delete(s.fleetNodes, id)
		_ = s.saveFleetLocked()
		s.fleetMu.Unlock()
		writeJSON(w, map[string]any{"deleted": id})
	case sub == "overview":
		if r.Method != http.MethodGet {
			methodError(w, "GET")
			return
		}
		s.fleetMu.Lock()
		s.ensureFleetLoadedLocked()
		nodes := make([]fleetNode, 0, len(s.fleetNodes))
		for _, n := range s.fleetNodes {
			nodes = append(nodes, n)
		}
		s.fleetMu.Unlock()
		sort.Slice(nodes, func(i, j int) bool { return nodes[i].Name < nodes[j].Name })

		type nodeStatus struct {
			ID          string `json:"id"`
			Name        string `json:"name"`
			BaseURL     string `json:"baseUrl"`
			Online      bool   `json:"online"`
			Version     string `json:"version,omitempty"`
			Torrents    int    `json:"torrents"`
			LibrarySize int    `json:"libraryCount"`
			FreeBytes   uint64 `json:"freeBytes"`
			Error       string `json:"error,omitempty"`
		}
		results := make([]nodeStatus, len(nodes))
		client := &http.Client{Timeout: 3 * time.Second}
		var wg sync.WaitGroup
		for i, n := range nodes {
			idx, node := i, n
			wg.Go(func() {
				st := nodeStatus{ID: node.ID, Name: node.Name, BaseURL: node.BaseURL}
				req, err := node.newRequest(r.Context(), http.MethodGet, "/api/state", nil)
				if err != nil {
					st.Error = err.Error()
					results[idx] = st
					return
				}
				resp, err := client.Do(req)
				if err != nil {
					st.Error = err.Error()
					results[idx] = st
					return
				}
				body, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
				resp.Body.Close()
				if resp.StatusCode >= 400 {
					st.Error = fmt.Sprintf("HTTP %d", resp.StatusCode)
					results[idx] = st
					return
				}
				var parsed struct {
					Torrents map[string]any `json:"Torrents"`
					Stats    struct {
						Version string `json:"Version"`
					} `json:"Stats"`
				}
				if json.Unmarshal(body, &parsed) == nil {
					st.Online = true
					st.Version = parsed.Stats.Version
					st.Torrents = len(parsed.Torrents)
				}
				if sReq, err := node.newRequest(r.Context(), http.MethodGet, "/api/storage/overview", nil); err == nil {
					if sResp, err := client.Do(sReq); err == nil {
						sb, _ := io.ReadAll(io.LimitReader(sResp.Body, 256<<10))
						sResp.Body.Close()
						var so struct {
							Roots []struct {
								FreeBytes uint64 `json:"freeBytes"`
							} `json:"roots"`
						}
						if json.Unmarshal(sb, &so) == nil && len(so.Roots) > 0 {
							st.FreeBytes = so.Roots[0].FreeBytes
						}
					}
				}
				if lReq, err := node.newRequest(r.Context(), http.MethodGet, "/api/media-library?storage=stored&limit=1", nil); err == nil {
					if lResp, err := client.Do(lReq); err == nil {
						lb, _ := io.ReadAll(io.LimitReader(lResp.Body, 64<<10))
						lResp.Body.Close()
						var lr struct {
							Total int `json:"total"`
						}
						if json.Unmarshal(lb, &lr) == nil {
							st.LibrarySize = lr.Total
						}
					}
				}
				results[idx] = st
			})
		}
		wg.Wait()
		writeJSON(w, map[string]any{"nodes": results})
	case sub == "media":
		if r.Method != http.MethodGet {
			methodError(w, "GET")
			return
		}
		s.fleetMu.Lock()
		s.ensureFleetLoadedLocked()
		nodes := make([]fleetNode, 0, len(s.fleetNodes))
		for _, n := range s.fleetNodes {
			nodes = append(nodes, n)
		}
		s.fleetMu.Unlock()

		var mu sync.Mutex
		aggregated := make([]map[string]any, 0)
		client := &http.Client{Timeout: 4 * time.Second}
		var wg sync.WaitGroup
		for _, n := range nodes {
			node := n
			wg.Go(func() {
				req, err := node.newRequest(r.Context(), http.MethodGet, "/api/media-library?storage=stored", nil)
				if err != nil {
					return
				}
				resp, err := client.Do(req)
				if err != nil {
					return
				}
				data, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
				resp.Body.Close()
				if resp.StatusCode != http.StatusOK {
					return
				}
				var lib struct {
					Items []map[string]any `json:"items"`
				}
				if json.Unmarshal(data, &lib) != nil {
					return
				}
				mu.Lock()
				for _, item := range lib.Items {
					itemID, _ := item["id"].(string)
					item["nodeId"] = node.ID
					item["nodeName"] = node.Name
					if itemID != "" {
						item["streamPath"] = fmt.Sprintf("/api/fleet/nodes/%s/stream/%s", url.PathEscape(node.ID), url.PathEscape(itemID))
					}
					aggregated = append(aggregated, item)
				}
				mu.Unlock()
			})
		}
		wg.Wait()
		writeJSON(w, map[string]any{"items": aggregated})
	case sub == "pull":
		if r.Method != http.MethodPost {
			methodError(w, "POST")
			return
		}
		if !s.enforceAdminProfile(w, r) {
			return
		}
		var req struct {
			NodeID string `json:"nodeId"`
			ItemID string `json:"itemId"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&req); err != nil {
			http.Error(w, "Invalid pull payload", http.StatusBadRequest)
			return
		}
		s.fleetMu.Lock()
		s.ensureFleetLoadedLocked()
		node, ok := s.fleetNodes[strings.TrimSpace(req.NodeID)]
		s.fleetMu.Unlock()
		if !ok {
			http.Error(w, "Fleet node not found", http.StatusNotFound)
			return
		}
		// Mint a 24h signed share stream URL on the peer node so local HTTP download pulls cleanly without leaking peer creds.
		payload, _ := json.Marshal(map[string]any{"itemId": req.ItemID, "ttlSeconds": 86400})
		shareReq, err := node.newRequest(r.Context(), http.MethodPost, "/api/media/share", bytes.NewReader(payload))
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		shareReq.Header.Set("Content-Type", "application/json")
		client := &http.Client{Timeout: 8 * time.Second}
		resp, err := client.Do(shareReq)
		if err != nil {
			http.Error(w, "Failed to reach peer node: "+err.Error(), http.StatusBadGateway)
			return
		}
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		resp.Body.Close()
		if resp.StatusCode >= 400 {
			http.Error(w, fmt.Sprintf("Peer returned %d: %s", resp.StatusCode, strings.TrimSpace(string(body))), http.StatusBadGateway)
			return
		}
		var shareResp struct {
			StreamPath string `json:"streamPath"`
		}
		if err := json.Unmarshal(body, &shareResp); err != nil || shareResp.StreamPath == "" {
			http.Error(w, "Invalid share response from peer node", http.StatusBadGateway)
			return
		}
		remoteURL := strings.TrimRight(node.BaseURL, "/") + shareResp.StreamPath
		if err := s.addExplicitHTTP(r.Context(), remoteURL, false); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		s.recordAudit(r, "fleet_pull", map[string]any{"nodeId": node.ID, "itemId": req.ItemID})
		writeJSON(w, map[string]any{"ok": true, "sourceUrl": remoteURL})
	default:
		http.NotFound(w, r)
	}
}
