package server

import (
	"encoding/json"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"
)

func (s *Server) serveMediaImport(w http.ResponseWriter, r *http.Request, id string) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodGet && r.Method != http.MethodPost {
		methodError(w, "GET, POST")
		return
	}
	if r.Method == http.MethodGet && r.URL.Query().Get("suggest") == "1" {
		item, exists := s.mediaLibrary.item(id)
		if !exists || item.DeleteState != "active" {
			http.NotFound(w, r)
			return
		}
		naming := suggestMediaOrganization(item)
		if !isVideoPath(item.Path) && s.media != nil && s.media.available {
			file, _, err := openMediaFile(item.DownloadDirectory, item.Path)
			if err != nil {
				http.Error(w, err.Error(), http.StatusConflict)
				return
			}
			source, err := s.media.addSource(file, item.Path)
			if err != nil {
				file.Close()
				http.Error(w, err.Error(), http.StatusConflict)
				return
			}
			defer s.media.removeSource(source)
			info, err := s.media.probe(r.Context(), source)
			if err != nil {
				http.Error(w, err.Error(), http.StatusConflict)
				return
			}
			for tag, target := range map[string]*string{
				"title": &naming.Title, "artist": &naming.Artist, "album": &naming.Album,
			} {
				if value := strings.TrimSpace(info.Tags[tag]); value != "" {
					*target = value
				}
			}
			for _, tag := range []string{"album_artist", "albumartist"} {
				if value := strings.TrimSpace(info.Tags[tag]); value != "" {
					naming.Artist = value
					break
				}
			}
			for _, field := range []struct {
				tag    string
				number *int
				maxVal int
			}{{"track", &naming.Track, 999}, {"disc", &naming.Disc, 99}} {
				if value := strings.TrimSpace(strings.Split(info.Tags[field.tag], "/")[0]); value != "" {
					number, err := strconv.Atoi(value)
					if err != nil || number < 0 || number > field.maxVal {
						log.Printf("Ignore non-numeric or out-of-range %s tag %q on %s", field.tag, value, item.Path)
						continue
					}
					*field.number = number
				}
			}
		}
		writeJSON(w, naming)
		return
	}
	request := struct {
		Scope  string            `json:"scope"`
		Naming mediaOrganization `json:"naming"`
		Token  string            `json:"token,omitempty"`
	}{Scope: "parent"}
	if r.Method == http.MethodPost {
		r.Body = http.MaxBytesReader(w, r.Body, 8192)
		defer r.Body.Close()
		decoder := json.NewDecoder(r.Body)
		decoder.DisallowUnknownFields()
		if decoder.Decode(&request) != nil || decoder.Decode(new(any)) != io.EOF {
			http.Error(w, "Invalid import request", http.StatusBadRequest)
			return
		}
	} else {
		values := r.URL.Query()
		if value := values.Get("scope"); value != "" {
			request.Scope = value
		}
		request.Naming = mediaOrganization{
			Category: values.Get("category"), Title: values.Get("title"),
			Artist: values.Get("artist"), Album: values.Get("album"),
			EpisodeTitle: values.Get("episodeTitle"), Resolution: values.Get("resolution"),
			Source: values.Get("source"), Codec: values.Get("codec"),
			Audio: values.Get("audio"),
		}
		for key, target := range map[string]*int{"year": &request.Naming.Year, "season": &request.Naming.Season, "episode": &request.Naming.Episode, "track": &request.Naming.Track, "disc": &request.Naming.Disc} {
			if value := values.Get(key); value != "" {
				number, err := strconv.Atoi(value)
				if err != nil {
					http.Error(w, "Invalid naming number", http.StatusBadRequest)
					return
				}
				*target = number
			}
		}
	}
	if request.Scope != "parent" && request.Scope != "folder" && request.Scope != "file" {
		http.Error(w, "Invalid import scope", http.StatusBadRequest)
		return
	}
	plan := mediaImportPlan{Naming: request.Naming, Scope: request.Scope}
	if err := s.mediaLibrary.prepareImportUnit(id, request.Scope == "folder", &plan, r.Method == http.MethodPost, request.Token); err != nil {
		log.Printf("Plan media import: %v", err)
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	writeJSON(w, plan)
}
