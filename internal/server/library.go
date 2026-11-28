package server

import (
	"container/heap"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const maxLibraryPageSize = 200
const maxLibraryDirectorySizeEntries = 25000

type libraryItem struct {
	Name       string
	Path       string
	Size       int64
	Modified   time.Time
	Directory  bool
	Ready      bool
	Incomplete bool           `json:",omitempty"`
	Review     *libraryReview `json:",omitempty"`
}

type libraryReview struct {
	ID       string
	State    string
	Decision string
}

type librarySummary struct {
	Completed  int `json:"completed"`
	Incomplete int `json:"incomplete"`
}

type libraryPage struct {
	Path       string          `json:"path"`
	Items      []libraryItem   `json:"items"`
	NextCursor string          `json:"nextCursor"`
	Total      int             `json:"total"`
	Summary    *librarySummary `json:"summary,omitempty"`
}

type libraryQuery struct {
	Path, Filter, Sort, Status string
	Limit                      int
	After                      *libraryItem
}

type libraryCursor struct {
	Version int         `json:"v"`
	Path    string      `json:"path"`
	Filter  string      `json:"q"`
	Sort    string      `json:"sort"`
	Status  string      `json:"status,omitempty"`
	Last    libraryItem `json:"last"`
}

func parseLibraryQuery(r *http.Request) (libraryQuery, error) {
	values, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		return libraryQuery{}, errors.New("invalid library query encoding")
	}
	q := libraryQuery{
		Path:   values.Get("path"),
		Filter: strings.ToLower(strings.TrimSpace(values.Get("q"))),
		Sort:   values.Get("sort"),
		Status: values.Get("status"),
		Limit:  100,
	}
	if q.Path != "" && !validDownloadPath(q.Path) {
		return q, errors.New("invalid library folder")
	}
	if utf8.RuneCountInString(q.Filter) > 200 {
		return q, errors.New("library filter must not exceed 200 characters")
	}
	if q.Sort == "" {
		q.Sort = "name"
	}
	if q.Sort != "name" && q.Sort != "newest" && q.Sort != "size" {
		return q, errors.New("invalid library sort order")
	}
	if q.Status == "all" {
		q.Status = ""
	}
	if q.Status != "" && q.Status != "completed" && q.Status != "incomplete" {
		return q, errors.New("invalid library status filter")
	}
	if value := values.Get("limit"); value != "" {
		limit, err := strconv.Atoi(value)
		if err != nil || limit < 1 || limit > maxLibraryPageSize {
			return q, fmt.Errorf("page size must be between 1 and %d", maxLibraryPageSize)
		}
		q.Limit = limit
	}
	if value := values.Get("cursor"); value != "" {
		if len(value) > 8192 {
			return q, errors.New("invalid library cursor")
		}
		data, err := base64.RawURLEncoding.DecodeString(value)
		if err != nil {
			return q, errors.New("invalid library cursor")
		}
		var cursor libraryCursor
		if err := json.Unmarshal(data, &cursor); err != nil || cursor.Version != 1 ||
			cursor.Path != q.Path || cursor.Filter != q.Filter || cursor.Sort != q.Sort || cursor.Status != q.Status ||
			!validDownloadPath(cursor.Last.Name) || strings.Contains(cursor.Last.Name, "/") {
			return q, errors.New("library cursor does not match this folder, filter, or sort")
		}
		q.After = &cursor.Last
	}
	return q, nil
}

func libraryLess(a, b libraryItem, order string) bool {
	if a.Directory != b.Directory {
		return a.Directory
	}
	if order == "size" && a.Size != b.Size {
		return a.Size > b.Size
	}
	if order == "newest" && !a.Modified.Equal(b.Modified) {
		return a.Modified.After(b.Modified)
	}
	lowerA, lowerB := strings.ToLower(a.Name), strings.ToLower(b.Name)
	if lowerA != lowerB {
		return naturalNameLess(lowerA, lowerB)
	}
	return a.Name < b.Name
}

func naturalNameLess(a, b string) bool {
	for len(a) > 0 && len(b) > 0 {
		if a[0] >= '0' && a[0] <= '9' && b[0] >= '0' && b[0] <= '9' {
			i, j := 0, 0
			for i < len(a) && a[i] >= '0' && a[i] <= '9' {
				i++
			}
			for j < len(b) && b[j] >= '0' && b[j] <= '9' {
				j++
			}
			x, y := strings.TrimLeft(a[:i], "0"), strings.TrimLeft(b[:j], "0")
			if len(x) != len(y) {
				return len(x) < len(y)
			}
			if x != y {
				return x < y
			}
			if i != j {
				return i < j
			}
			a, b = a[i:], b[j:]
			continue
		}
		if a[0] != b[0] {
			return a[0] < b[0]
		}
		a, b = a[1:], b[1:]
	}
	return len(a) < len(b)
}

// Keep only the next page in memory, with its largest item at the heap root.
type libraryHeap struct {
	items []libraryItem
	order string
}

func (h libraryHeap) Len() int           { return len(h.items) }
func (h libraryHeap) Less(i, j int) bool { return libraryLess(h.items[j], h.items[i], h.order) }
func (h libraryHeap) Swap(i, j int)      { h.items[i], h.items[j] = h.items[j], h.items[i] }
func (h *libraryHeap) Push(value any)    { h.items = append(h.items, value.(libraryItem)) }
func (h *libraryHeap) Pop() any {
	last := h.items[len(h.items)-1]
	h.items = h.items[:len(h.items)-1]
	return last
}

func readLibrary(ctx context.Context, directory string, q libraryQuery) (libraryPage, error) {
	return readLibraryClassified(ctx, directory, q, nil)
}

func readLibraryClassified(ctx context.Context, directory string, q libraryQuery, classify func(string) (bool, bool)) (libraryPage, error) {
	result := libraryPage{Path: q.Path, Items: []libraryItem{}}
	if q.Path == "" && classify != nil {
		result.Summary = &librarySummary{}
	}
	var root *os.Root
	var err error
	name := q.Path
	if name == "" {
		root, err = os.OpenRoot(directory)
		name = "."
	} else {
		root, err = openDownloadRoot(directory, name)
	}
	if err != nil {
		return result, err
	}
	defer root.Close()
	folder, err := root.Open(name)
	if err != nil {
		return result, err
	}
	defer folder.Close()
	info, err := folder.Stat()
	if err != nil {
		return result, err
	}
	if !info.IsDir() {
		return result, errors.New("library path is not a folder")
	}
	best := &libraryHeap{order: q.Sort}
	candidates := 0
	dirSizeBudget := maxLibraryDirectorySizeEntries
	for {
		if err := ctx.Err(); err != nil {
			return result, err
		}
		entries, readErr := folder.ReadDir(128)
		if readErr != nil && !errors.Is(readErr, io.EOF) {
			return result, readErr
		}
		for _, entry := range entries {
			if err := ctx.Err(); err != nil {
				return result, err
			}
			if !validDownloadPath(entry.Name()) || entry.Type()&os.ModeSymlink != 0 ||
				(!entry.IsDir() && !entry.Type().IsRegular()) ||
				!strings.Contains(strings.ToLower(entry.Name()), q.Filter) {
				continue
			}
			info, err := entry.Info()
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			if err != nil {
				return result, err
			}
			if !info.IsDir() && !info.Mode().IsRegular() {
				continue
			}
			itemPath := path.Join(q.Path, entry.Name())
			ready, incomplete := true, false
			if classify != nil {
				ready, incomplete = classify(itemPath)
			}
			if result.Summary != nil {
				if incomplete {
					result.Summary.Incomplete++
				} else if ready {
					result.Summary.Completed++
				}
			}
			if q.Status == "completed" && (!ready || incomplete) {
				continue
			}
			if q.Status == "incomplete" && !incomplete {
				continue
			}
			item := libraryItem{
				Name:       entry.Name(),
				Path:       itemPath,
				Size:       info.Size(),
				Modified:   info.ModTime(),
				Directory:  info.IsDir(),
				Ready:      ready,
				Incomplete: incomplete,
			}
			if item.Directory {
				size, err := directoryContentSize(ctx, root, path.Join(name, entry.Name()), &dirSizeBudget)
				if err != nil {
					return result, err
				}
				item.Size = size
			}
			result.Total++
			if q.After != nil && !libraryLess(*q.After, item, q.Sort) {
				continue
			}
			candidates++
			if best.Len() < q.Limit {
				heap.Push(best, item)
			} else if libraryLess(item, best.items[0], q.Sort) {
				best.items[0] = item
				heap.Fix(best, 0)
			}
		}
		if errors.Is(readErr, io.EOF) {
			break
		}
	}
	sort.Slice(best.items, func(i, j int) bool { return libraryLess(best.items[i], best.items[j], q.Sort) })
	result.Items = append(result.Items, best.items...)
	if candidates > q.Limit && len(result.Items) > 0 {
		anchor := result.Items[len(result.Items)-1]
		anchor.Path = ""
		anchor.Incomplete = false
		anchor.Ready = false
		data, err := json.Marshal(libraryCursor{
			Version: 1, Path: q.Path, Filter: q.Filter, Sort: q.Sort, Status: q.Status, Last: anchor,
		})
		if err != nil {
			return result, err
		}
		result.NextCursor = base64.RawURLEncoding.EncodeToString(data)
	}
	return result, nil
}

func directoryContentSize(ctx context.Context, root *os.Root, dirPath string, budget *int) (int64, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if *budget <= 0 {
		return 0, nil
	}
	dir, err := root.Open(dirPath)
	if err != nil {
		return 0, nil
	}
	defer dir.Close()
	var total int64
	for *budget > 0 {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		entries, readErr := dir.ReadDir(min(128, *budget))
		if readErr != nil && !errors.Is(readErr, io.EOF) {
			return total, nil
		}
		*budget -= len(entries)
		for _, entry := range entries {
			if err := ctx.Err(); err != nil {
				return 0, err
			}
			if !validDownloadPath(entry.Name()) || entry.Type()&os.ModeSymlink != 0 {
				continue
			}
			if entry.IsDir() {
				sub, err := directoryContentSize(ctx, root, path.Join(dirPath, entry.Name()), budget)
				if err != nil {
					return 0, err
				}
				total += sub
				continue
			}
			if !entry.Type().IsRegular() {
				continue
			}
			info, err := entry.Info()
			if err == nil && info.Mode().IsRegular() {
				total += info.Size()
			}
		}
		if errors.Is(readErr, io.EOF) {
			break
		}
	}
	return total, nil
}

func (s *Server) serveLibrary(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		methodError(w, "GET")
		return
	}
	query, err := parseLibraryQuery(r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	s.libraryOnce.Do(func() { s.librarySlots = make(chan struct{}, 2) })
	select {
	case s.librarySlots <- struct{}{}:
		defer func() { <-s.librarySlots }()
	default:
		w.Header().Set("Retry-After", "2")
		http.Error(w, "Library is busy; retry this folder shortly", http.StatusTooManyRequests)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	directory := s.engine.Config().DownloadDirectory
	page, err := readLibraryClassified(ctx, directory, query, s.engine.PathClassifier())
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			http.Error(w, "Library scan timed out; use a more specific folder or filter", http.StatusGatewayTimeout)
		} else if errors.Is(err, context.Canceled) {
			http.Error(w, "Library request cancelled", http.StatusRequestTimeout)
		} else {
			http.Error(w, "Unable to open this library folder", http.StatusNotFound)
		}
		return
	}
	if s.mediaLibrary != nil {
		s.mediaLibrary.annotateReviews(directory, page.Items)
	}
	writeJSON(w, page)
}

func (m *mediaLibraryManager) annotateReviews(directory string, files []libraryItem) {
	m.mu.Lock()
	defer m.mu.Unlock()
	byPath := make(map[string]*libraryItem, len(files))
	for index := range files {
		byPath[files[index].Path] = &files[index]
	}
	for _, item := range m.items {
		name, owner := item.Path, item.DownloadDirectory
		if item.Archive != nil && item.Archive.SourceDirectory == directory {
			name, owner = item.Archive.SourcePath, item.Archive.SourceDirectory
		}
		file := byPath[name]
		if owner != directory || item.DeleteState != "active" || !m.visibleInLibrary(item) ||
			file == nil && item.DownloadDirectory != directory {
			continue
		}
		if file != nil && (!file.Ready || file.Incomplete) {
			continue
		}
		if file != nil && item.Archive != nil && (file.Size != item.Size || !file.Modified.Equal(item.Archive.SourceModifiedAt)) {
			continue
		}
		state := "preparing"
		if item.ContentState == "missing" {
			state = "missing"
		} else if item.PreviewState == "error" {
			state = "error"
		} else if (file == nil || file.Ready) && item.ContentState == "ready" && item.PreviewState == "ready" {
			state = "ready"
		}
		if file != nil {
			file.Review = &libraryReview{ID: item.ID, State: state, Decision: item.Decision}
		}
		for parent := path.Dir(name); validDownloadPath(parent); parent = path.Dir(parent) {
			folder := byPath[parent]
			if folder == nil || !folder.Directory || !folder.Ready || folder.Incomplete {
				continue
			}
			previous := mediaLibraryItem{}
			if folder.Review != nil {
				previous = m.items[folder.Review.ID]
			}
			if folder.Review == nil || preferredMediaRepresentative(item, previous) {
				folder.Review = &libraryReview{ID: item.ID, State: state, Decision: item.Decision}
			}
		}
	}
}

func preferredMediaRepresentative(item, previous mediaLibraryItem) bool {
	if isVideoPath(item.Path) != isVideoPath(previous.Path) {
		return isVideoPath(item.Path)
	}
	if depth, previousDepth := strings.Count(item.Path, "/"), strings.Count(previous.Path, "/"); depth != previousDepth {
		return depth < previousDepth
	}
	if item.Size != previous.Size {
		return item.Size > previous.Size
	}
	return item.ID < previous.ID
}
