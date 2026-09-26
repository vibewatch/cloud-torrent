package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// P5732 links the exact IMDb-verified Wikidata work to a Bangumi subject.
// Never guess across unrelated seasons using title similarity.
func (s *Server) fetchBangumiChineseMetadata(ctx context.Context, entity wikidataEntity) (localizedMetadata, error) {
	var id int64
	for _, claim := range entity.Claims["P5732"] {
		var text string
		if claim.Rank == "deprecated" || claim.Mainsnak.SnakType != "value" {
			continue
		}
		if json.Unmarshal(claim.Mainsnak.DataValue.Value, &text) != nil {
			return localizedMetadata{}, errors.New("invalid Bangumi subject identity")
		}
		value, err := strconv.ParseInt(text, 10, 64)
		if err != nil || value <= 0 || strconv.FormatInt(value, 10) != text || id != 0 && id != value {
			return localizedMetadata{}, errors.New("invalid or ambiguous Bangumi subject identity")
		}
		id = value
	}
	if id == 0 {
		return localizedMetadata{}, nil
	}
	data, err := s.fetchProviderBytes(ctx, fmt.Sprintf("https://api.bgm.tv/v0/subjects/%d", id), 2<<20, "api.bgm.tv")
	if err != nil {
		return localizedMetadata{}, fmt.Errorf("Bangumi metadata: %w", err)
	}
	var subject struct {
		ID      int64  `json:"id"`
		Type    int    `json:"type"`
		Name    string `json:"name_cn"`
		Summary string `json:"summary"`
	}
	if err := json.Unmarshal(data, &subject); err != nil {
		return localizedMetadata{}, fmt.Errorf("invalid Bangumi metadata: %w", err)
	}
	if subject.ID != id || subject.Type != 2 && subject.Type != 6 {
		return localizedMetadata{}, errors.New("Bangumi returned a different subject or non-video work")
	}
	metadata := localizedMetadata{SourceName: "Bangumi", SourceURL: fmt.Sprintf("https://bgm.tv/subject/%d", id)}
	if hasChineseText(subject.Name) {
		metadata.Name = strings.TrimSpace(subject.Name)
	}
	if hasChineseText(subject.Summary) {
		metadata.Summary = strings.TrimSpace(subject.Summary)
	}
	return metadata, nil
}
