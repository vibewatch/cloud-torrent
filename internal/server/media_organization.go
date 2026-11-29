package server

import (
	"errors"
	"fmt"
	"path"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

type mediaOrganization struct {
	Category     string `json:"category"`
	Title        string `json:"title"`
	Year         int    `json:"year,omitempty"`
	Season       int    `json:"season,omitempty"`
	Episode      int    `json:"episode,omitempty"`
	EpisodeTitle string `json:"episodeTitle,omitempty"`
	Resolution   string `json:"resolution,omitempty"`
	Source       string `json:"source,omitempty"`
	Codec        string `json:"codec,omitempty"`
	Audio        string `json:"audio,omitempty"`
	Artist       string `json:"artist,omitempty"`
	Album        string `json:"album,omitempty"`
	Track        int    `json:"track,omitempty"`
	Disc         int    `json:"disc,omitempty"`
}

type mediaImportFile struct {
	ID       string `json:"id"`
	Source   string `json:"source"`
	Target   string `json:"target"`
	Category string `json:"category"`
}

type mediaImportPlan struct {
	Naming      mediaOrganization `json:"naming"`
	Scope       string            `json:"scope"`
	Destination string            `json:"destination"`
	Files       []mediaImportFile `json:"files"`
	Subtitles   []mediaImportFile `json:"subtitles,omitempty"`
	Skipped     []mediaImportSkip `json:"skipped,omitempty"`
	Token       string            `json:"token"`
}

type mediaImportSkip struct {
	Source string `json:"source"`
	Reason string `json:"reason"`
}

var organizationEpisode = regexp.MustCompile(`(?i)\bS(\d{1,2})E(\d{1,3})((?:-?(?:S\d{1,2})?E\d{1,3})*)\b`)
var organizationStandaloneEpisode = regexp.MustCompile(`(?i)\bEP(\d{1,3})\b`)
var organizationTrailingYear = regexp.MustCompile(`\s*[\[(](19\d{2}|20\d{2}|21\d{2})[\])]\s*$`)
var organizationPart = regexp.MustCompile(`(?i)\b(?:part|pt|cd|disc)[ ._-]?(\d{1,2})\b`)
var organizationResolution = regexp.MustCompile(`(?i)\b(2160p|1080p|1080i|720p|576p|480p|4K|8K)\b`)
var organizationSource = regexp.MustCompile(`(?i)\b(BluRay[ .-]REMUX|BDREMUX|WEB[- .]?DL|WEBRip|BluRay|BDRip|BRRip|HDTV|DVDRip|DVD|REMUX)\b`)
var organizationCodec = regexp.MustCompile(`(?i)\b(x264|x265|H[ .]?264|H[ .]?265|HEVC|AV1|XviD)\b`)
var organizationAudio = regexp.MustCompile(`(?i)\b(DD[P+]?[257]\.[01]|DTS(?:-HD(?:[ .]MA)?)?(?:[ .][257]\.[01])?|AAC(?:[257]\.[01])?|EAC3|AC3|FLAC|TrueHD(?:[ .][257]\.[01])?|Atmos)\b`)
var organizationTrack = regexp.MustCompile(`^(\d{1,3})[ ._-]+(.+)$`)
var organizationClipDate = regexp.MustCompile(`(?:^|[ ._-])(?:\d{2}|\d{4})[._-](?:0[1-9]|1[0-2])[._-](?:0[1-9]|[12]\d|3[01])(?:[ ._-]|$)`)
var organizationExtraName = regexp.MustCompile(`(?i)(?:^|[ ._-])(?:sample|trailer|teaser|featurette)(?:$|[ ._-]+(?:2160p|1080p|720p|480p|WEB|BluRay|x264|x265)\b)`)
var organizationDeletedScene = regexp.MustCompile(`(?i)(?:^|[ ._-])deleted[ ._-]+scenes?(?:$|[ ._-]*\d+\b|[ ._-]+(?:2160p|1080p|720p|480p|WEB|BluRay|x264|x265)\b)`)
var organizationSeasonFolder = regexp.MustCompile(`(?i)^(?:season[ ._-]*|s)\d{1,2}$`)

func seriesTitleFromFolder(directory string) string {
	for directory != "." && directory != "/" {
		name := path.Base(directory)
		if organizationSeasonFolder.MatchString(name) {
			directory = path.Dir(directory)
			continue
		}
		switch strings.ToLower(name) {
		case "tv", "series", "tv series", "downloads", "download", "videos", "video", "pack", "bundle", "episodes", "season", "seasons":
			return ""
		}
		return name
	}
	return ""
}

func nonFeatureVideo(item mediaLibraryItem) bool {
	for _, directory := range strings.Split(strings.ToLower(path.Dir(item.Path)), "/") {
		switch directory {
		case "extras", "featurettes", "featurette", "samples", "sample", "trailers", "trailer", "clips", "bonus", "bonus features", "deleted scenes", "interviews", "teasers":
			return true
		}
	}
	stem := strings.TrimSuffix(item.FileName, path.Ext(item.FileName))
	name := strings.ToLower(strings.Join(strings.Fields(strings.NewReplacer(".", " ", "_", " ", "-", " ").Replace(stem)), " "))
	switch name {
	case "sample", "trailer", "teaser", "interview", "meet the filmmakers", "behind the scenes", "deleted scene", "deleted scenes":
		if item.Catalog.Kind == "movie" && item.Catalog.Year >= 1888 && item.Catalog.Year <= 2200 &&
			strings.EqualFold(strings.TrimSpace(item.Catalog.Name), name) {
			return false
		}
		return true
	}
	if organizationDeletedScene.MatchString(stem) {
		if item.Catalog.Kind == "movie" && item.Catalog.Year >= 1888 && item.Catalog.Year <= 2200 &&
			strings.EqualFold(strings.TrimSpace(item.Catalog.Name), name) {
			return false
		}
		return true
	}
	return organizationExtraName.MatchString(stem) ||
		item.Catalog.Name == "" && organizationClipDate.MatchString(stem) &&
			!organizationEpisode.MatchString(stem) && !organizationStandaloneEpisode.MatchString(stem)
}

func identifiedVideo(item mediaLibraryItem) bool {
	if nonFeatureVideo(item) {
		return false
	}
	naming := suggestMediaOrganization(item)
	if _, err := validateMediaOrganization(naming); err != nil {
		return false
	}
	if item.Catalog.Name != "" {
		return item.Catalog.Kind == "movie" || item.Catalog.Kind == "series"
	}
	stem := strings.TrimSuffix(item.FileName, path.Ext(item.FileName))
	if naming.Category == "series" {
		return organizationEpisode.MatchString(stem) || organizationStandaloneEpisode.MatchString(stem)
	}
	title, year := parseTorrentMovieTitle(stem)
	return title != "" && year > 0 &&
		(organizationResolution.MatchString(stem) || organizationSource.MatchString(stem) || organizationCodec.MatchString(stem))
}

func importSiblingReason(item mediaLibraryItem, category string) string {
	if category == "music" {
		if isVideoPath(item.Path) {
			return "Not part of the selected music import."
		}
		return ""
	}
	if !isVideoPath(item.Path) {
		return "Not a movie or TV episode; left in downloads."
	}
	if nonFeatureVideo(item) {
		return "Clips, samples, trailers and featurettes stay in downloads."
	}
	naming := suggestMediaOrganization(item)
	if naming.Category != category {
		return "Not part of the selected movie or TV import."
	}
	if !identifiedVideo(item) {
		return "Movie or TV identity is unconfirmed; left in downloads."
	}
	return ""
}

func libraryName(value string) (string, error) {
	value = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || strings.ContainsRune(`/\:*?"<>|`, r) {
			return '-'
		}
		return r
	}, value)
	value = strings.Trim(strings.Join(strings.Fields(value), " "), ". ")
	if value == "" || utf8.RuneCountInString(value) > 100 || len(value) > 180 {
		return "", errors.New("library names must contain 1 to 100 characters and at most 180 bytes")
	}
	return value, nil
}

func suggestMediaOrganization(item mediaLibraryItem) mediaOrganization {
	stem := strings.TrimSuffix(item.FileName, path.Ext(item.FileName))
	naming := mediaOrganization{Category: "movie", Title: stem}
	naming.Resolution = strings.ToLower(organizationResolution.FindString(stem))
	naming.Source = organizationSource.FindString(stem)
	if strings.EqualFold(strings.NewReplacer(".", "", "-", "", " ", "").Replace(naming.Source), "webdl") {
		naming.Source = "WEB-DL"
	}
	naming.Codec = organizationCodec.FindString(stem)
	naming.Audio = organizationAudio.FindString(stem)
	if strings.EqualFold(strings.NewReplacer(".", "", " ", "").Replace(naming.Codec), "h264") {
		naming.Codec = "H.264"
	} else if strings.EqualFold(strings.NewReplacer(".", "", " ", "").Replace(naming.Codec), "h265") {
		naming.Codec = "H.265"
	}
	if !isVideoPath(item.Path) {
		naming.Category, naming.Artist = "music", "Unknown Artist"
		naming.Album = path.Base(path.Dir(item.Path))
		if naming.Album == "." {
			naming.Album = "Singles"
		}
		if match := organizationTrack.FindStringSubmatch(stem); match != nil {
			naming.Track, _ = strconv.Atoi(match[1])
			naming.Title = match[2]
		}
		return naming
	}
	if item.Catalog.Name != "" {
		naming.Title, naming.Year = item.Catalog.Name, item.Catalog.Year
		if item.Catalog.Kind == "series" {
			naming.Category, naming.Season, naming.Episode = "series", item.Catalog.Season, item.Catalog.Episode
			naming.EpisodeTitle = item.Catalog.EpisodeName
		}
		return naming
	}
	if match := organizationEpisode.FindStringSubmatch(stem); match != nil {
		naming.Category = "series"
		naming.Season, _ = strconv.Atoi(match[1])
		naming.Episode, _ = strconv.Atoi(match[2])
		naming.Title = strings.Trim(stem[:strings.Index(strings.ToLower(stem), strings.ToLower(match[0]))], " ._-")
		if naming.Title == "" {
			naming.Title = seriesTitleFromFolder(path.Dir(item.Path))
		}
		naming.Title, naming.Year = splitSeriesTitleYear(naming.Title)
		if naming.Year == 0 {
			if folderTitle, folderYear := splitSeriesTitleYear(seriesTitleFromFolder(path.Dir(item.Path))); folderYear > 0 && strings.EqualFold(naming.Title, folderTitle) {
				naming.Year = folderYear
			}
		}
		remainder := stem[strings.Index(strings.ToLower(stem), strings.ToLower(match[0]))+len(match[0]):]
		naming.EpisodeTitle = extractEpisodeTitleRemainder(remainder)
	} else if loc := organizationStandaloneEpisode.FindStringSubmatchIndex(stem); loc != nil {
		ep, _ := strconv.Atoi(stem[loc[2]:loc[3]])
		if ep > 0 {
			naming.Category = "series"
			naming.Season, naming.Episode = 1, ep
			naming.Title = strings.Trim(stem[:loc[0]], " ._-[]()")
			if naming.Title == "" {
				naming.Title = seriesTitleFromFolder(path.Dir(item.Path))
			}
			naming.Title, naming.Year = splitSeriesTitleYear(naming.Title)
			if naming.Year == 0 {
				if folderTitle, folderYear := splitSeriesTitleYear(seriesTitleFromFolder(path.Dir(item.Path))); folderYear > 0 && strings.EqualFold(naming.Title, folderTitle) {
					naming.Year = folderYear
				}
			}
			naming.EpisodeTitle = extractEpisodeTitleRemainder(stem[loc[1]:])
		}
	} else {
		candidate := stem
		if parent := path.Dir(item.Path); parent != "." {
			candidate = path.Base(parent)
		}
		title, year := parseTorrentMovieTitle(stem)
		parentTitle, parentYear := parseTorrentMovieTitle(candidate)
		if year > 0 {
			naming.Title, naming.Year = title, year
		} else if parentYear > 0 {
			naming.Title, naming.Year = parentTitle, parentYear
		}
	}
	naming.Title = strings.Join(strings.Fields(strings.NewReplacer(".", " ", "_", " ").Replace(naming.Title)), " ")
	return naming
}

func splitSeriesTitleYear(raw string) (string, int) {
	cleaned := strings.Join(strings.Fields(strings.NewReplacer(".", " ", "_", " ").Replace(strings.Trim(raw, " ._-"))), " ")
	if match := organizationTrailingYear.FindStringSubmatch(cleaned); match != nil {
		prefix := strings.Trim(cleaned[:len(cleaned)-len(match[0])], " _-")
		if prefix != "" {
			year, _ := strconv.Atoi(match[1])
			return prefix, year
		}
	}
	if title, year := parseTorrentMovieTitle(raw); year > 0 && title != "" {
		return title, year
	}
	return cleaned, 0
}

func extractEpisodeTitleRemainder(remainder string) string {
	boundary := len(remainder)
	for _, pattern := range []*regexp.Regexp{organizationResolution, organizationSource, organizationAudio, organizationCodec} {
		if offset := pattern.FindStringIndex(remainder); offset != nil && offset[0] < boundary {
			boundary = offset[0]
		}
	}
	if boundary < len(remainder) {
		return strings.Trim(strings.NewReplacer(".", " ", "_", " ").Replace(remainder[:boundary]), " _-([")
	}
	return ""
}

func validateMediaOrganization(naming mediaOrganization) (mediaOrganization, error) {
	if naming.Category != "movie" && naming.Category != "series" && naming.Category != "music" {
		return naming, errors.New("choose Movies, TV Series or Music")
	}
	var err error
	naming.Title, err = libraryName(naming.Title)
	if err != nil {
		return naming, err
	}
	if naming.Category == "movie" && naming.Year == 0 {
		return naming, errors.New("a four-digit release year is required for movies")
	}
	if naming.Year != 0 && (naming.Year < 1888 || naming.Year > 2200) {
		return naming, errors.New("year must be between 1888 and 2200")
	}
	if naming.Season < 0 || naming.Season > 99 || naming.Episode < 0 || naming.Episode > 999 {
		return naming, errors.New("season and episode are outside the supported range")
	}
	if naming.Category == "series" && naming.Episode == 0 {
		return naming, errors.New("an episode number is required for TV Series")
	}
	if naming.EpisodeTitle != "" {
		if naming.EpisodeTitle, err = libraryName(naming.EpisodeTitle); err != nil {
			return naming, err
		}
	}
	for _, field := range []struct {
		value   *string
		label   string
		pattern *regexp.Regexp
	}{
		{&naming.Resolution, "resolution", organizationResolution},
		{&naming.Source, "source", organizationSource},
		{&naming.Audio, "audio format", organizationAudio},
		{&naming.Codec, "codec", organizationCodec},
	} {
		value := strings.TrimSpace(*field.value)
		if value != "" && (len(value) > 32 || !strings.EqualFold(field.pattern.FindString(value), value)) {
			return naming, fmt.Errorf("%s must be a recognized technical label, without a release group", field.label)
		}
		*field.value = strings.ReplaceAll(value, " ", ".")
	}
	if strings.EqualFold(strings.NewReplacer(" ", "", ".", "", "-", "").Replace(naming.Source), "webdl") {
		naming.Source = "WEB-DL"
	}
	for _, codec := range []string{"264", "265"} {
		if strings.EqualFold(strings.NewReplacer(" ", "", ".", "").Replace(naming.Codec), "h"+codec) {
			naming.Codec = "H." + codec
		}
	}
	if naming.Category == "music" {
		if naming.Track < 0 || naming.Track > 999 || naming.Disc < 0 || naming.Disc > 99 {
			return naming, errors.New("track and disc numbers are outside the supported range")
		}
		if naming.Artist == "" {
			naming.Artist = "Unknown Artist"
		}
		if naming.Album == "" {
			naming.Album = "Singles"
		}
		if naming.Artist, err = libraryName(naming.Artist); err != nil {
			return naming, err
		}
		if naming.Album, err = libraryName(naming.Album); err != nil {
			return naming, err
		}
	}
	return naming, nil
}

func organizedMediaPath(item mediaLibraryItem, naming mediaOrganization) (string, error) {
	naming, err := validateMediaOrganization(naming)
	if err != nil {
		return "", err
	}
	extension := strings.ToLower(path.Ext(item.Path))
	if naming.Category == "music" && isVideoPath(item.Path) || naming.Category != "music" && !isVideoPath(item.Path) {
		return "", errors.New("choose Music for audio files, or Movies/TV Series for video files")
	}
	name := naming.Title
	if naming.Year > 0 {
		name += fmt.Sprintf(" (%d)", naming.Year)
	}
	switch naming.Category {
	case "movie":
		parts := []string{dottedLibraryTitle(naming.Title), strconv.Itoa(naming.Year)}
		if match := organizationPart.FindStringSubmatch(item.FileName); match != nil {
			part, _ := strconv.Atoi(match[1])
			parts = append(parts, fmt.Sprintf("Part%02d", part))
		}
		parts = appendTechnicalNaming(parts, naming)
		return checkedOrganizedPath(path.Join("Movies", name, strings.Join(parts, ".")+extension))
	case "series":
		episode := fmt.Sprintf("S%02dE%02d", naming.Season, naming.Episode)
		if match := organizationEpisode.FindStringSubmatch(item.FileName); match != nil && match[3] != "" {
			season, _ := strconv.Atoi(match[1])
			first, _ := strconv.Atoi(match[2])
			if naming.Season != season || naming.Episode != first {
				return "", errors.New("multi-episode files must retain their original season and first episode")
			}
			episode += strings.ToUpper(match[3])
		}
		parts := []string{dottedLibraryTitle(naming.Title), episode}
		if naming.EpisodeTitle != "" {
			parts = append(parts, dottedLibraryTitle(naming.EpisodeTitle))
		}
		parts = appendTechnicalNaming(parts, naming)
		return checkedOrganizedPath(path.Join("TV", name, fmt.Sprintf("Season %02d", naming.Season), strings.Join(parts, ".")+extension))
	default:
		track := naming.Title
		if naming.Track > 0 {
			track = fmt.Sprintf("%02d - %s", naming.Track, track)
		}
		folder := path.Join("Music", naming.Artist, naming.Album)
		if naming.Disc > 0 {
			folder = path.Join(folder, fmt.Sprintf("Disc %02d", naming.Disc))
		}
		return checkedOrganizedPath(path.Join(folder, track+extension))
	}
}

func checkedOrganizedPath(name string) (string, error) {
	for _, component := range strings.Split(name, "/") {
		if len(component) > 255 {
			return "", errors.New("the organized filename exceeds 255 bytes; shorten the title or episode title")
		}
	}
	return name, nil
}

func dottedLibraryTitle(value string) string {
	return strings.Join(strings.Fields(strings.NewReplacer(".", " ", "_", " ").Replace(value)), ".")
}

func appendTechnicalNaming(parts []string, naming mediaOrganization) []string {
	for _, value := range []string{naming.Resolution, naming.Source, naming.Audio, naming.Codec} {
		if value != "" {
			parts = append(parts, value)
		}
	}
	return parts
}

func storedMediaCategory(item mediaLibraryItem) string {
	if item.LibraryCategory != "" {
		return item.LibraryCategory
	}
	if !isVideoPath(item.Path) {
		return "music"
	}
	if item.Catalog.Kind == "series" || strings.HasPrefix(item.Path, "TV/") ||
		organizationEpisode.MatchString(item.FileName) || organizationStandaloneEpisode.MatchString(item.FileName) {
		return "series"
	}
	return "movie"
}

func organizedMediaGroup(name string) string {
	parts := strings.Split(name, "/")
	if len(parts) >= 3 && (parts[0] == "Movies" || parts[0] == "TV") {
		return strings.Join(parts[:2], "/")
	}
	if len(parts) >= 4 && parts[0] == "Music" {
		return strings.Join(parts[:3], "/")
	}
	return ""
}
