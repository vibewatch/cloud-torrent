package server

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

func (s *Server) serveSearch(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		methodError(w, "GET")
		return
	}
	query := strings.TrimSpace(r.URL.Query().Get("q"))
	page, err := strconv.Atoi(r.URL.Query().Get("page"))
	if r.URL.Query().Get("page") == "" {
		page, err = 1, nil
	}
	if len(query) < 2 || len(query) > 200 || err != nil || page < 1 || page > 1000 {
		http.Error(w, "Use a search of 2-200 characters and a page between 1 and 1000", http.StatusBadRequest)
		return
	}
	params := url.Values{
		"q":    {`(` + query + `) AND format:"Archive BitTorrent" AND -mediatype:collection`},
		"fl[]": {"identifier", "title"}, "rows": {"20"},
		"page": {strconv.Itoa(page)}, "output": {"json"},
	}
	data, err := s.fetchRemote(r.Context(), "https://archive.org/advancedsearch.php?"+params.Encode(), 2<<20)
	if err != nil {
		http.Error(w, "Internet Archive search unavailable: "+err.Error(), http.StatusBadGateway)
		return
	}
	var response struct {
		Response struct {
			NumFound int `json:"numFound"`
			Docs     []struct {
				Identifier string `json:"identifier"`
				Title      string `json:"title"`
			} `json:"docs"`
		} `json:"response"`
	}
	if err := json.Unmarshal(data, &response); err != nil {
		http.Error(w, "Invalid search provider response", http.StatusBadGateway)
		return
	}
	type result struct {
		Name    string `json:"name"`
		Torrent string `json:"torrent"`
		URL     string `json:"url"`
	}
	results := make([]result, 0, len(response.Response.Docs))
	for _, doc := range response.Response.Docs {
		if doc.Identifier == "" {
			continue
		}
		id := url.PathEscape(doc.Identifier)
		title := doc.Title
		if title == "" {
			title = doc.Identifier
		}
		results = append(results, result{title, "https://archive.org/download/" + id + "/" + id + "_archive.torrent", "https://archive.org/details/" + id})
	}
	writeJSON(w, struct {
		Results []result `json:"results"`
		More    bool     `json:"more"`
	}{results, response.Response.NumFound > page*20})
}
