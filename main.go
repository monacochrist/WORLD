package main

import (
	"encoding/json"
	"fmt"
	"html/template"
	"io"
	"log"
	"net/http"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"
)

type Button struct {
	Text      string  `json:"text"`
	HoverText string  `json:"hover_text"`
	URL       string  `json:"url"`
	Enabled   bool    `json:"enabled"`
	X         float64 `json:"x"`
	Y         float64 `json:"y"`
}

type AlbumTrack struct {
	Name    string `json:"name"`
	URL     string `json:"url"`
	Streams int    `json:"streams"`
}

type Album struct {
	Name     string       `json:"name"`
	ImageURL string       `json:"image_url"`
	Tracks   []AlbumTrack `json:"tracks"`
	X        float64      `json:"x"`
	Y        float64      `json:"y"`
}

type ArtistData struct {
	Title        string   `json:"title"`
	BgColor      string   `json:"bg_color"`
	TitleColor   string   `json:"title_color"`
	Buttons      []Button `json:"buttons"`
	AudioTracks  []any    `json:"audio_tracks"`
	Albums       []Album  `json:"albums"`
	MonthlyUsers int      `json:"monthly_users"`
}

type PlaylistTrack struct {
	Artist string `json:"artist"`
	Name   string `json:"name"`
	URL    string `json:"url"`
	Domain string `json:"domain"`
}

type Playlist struct {
	Name   string          `json:"name"`
	Tracks []PlaylistTrack `json:"tracks"`
}

type Config struct {
	Artists []struct {
		Domain string `json:"domain"`
		Name   string `json:"name"`
	} `json:"artists"`
}

var (
	cfg       Config
	cfgMu     sync.RWMutex
	cache     = make(map[string]*ArtistData)
	cacheMu   sync.RWMutex
	cacheTime = make(map[string]time.Time)
)

func loadConfig() {
	data, err := os.ReadFile("config.json")
	if err != nil {
		log.Fatalf("config: %v", err)
	}
	cfgMu.Lock()
	defer cfgMu.Unlock()
	json.Unmarshal(data, &cfg)
}

func fetchArtistData(domain string) (*ArtistData, error) {
	proto := "https://"
	if strings.Contains(domain, "localhost") {
		proto = "http://"
	}
	resp, err := http.Get(proto + domain + "/")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}

	re := regexp.MustCompile(`const initialCfg\s*=\s*(\{[\s\S]*?\});`)
	m := re.FindSubmatch(body)
	if m == nil {
		return nil, fmt.Errorf("initialCfg not found on %s", domain)
	}

	var data ArtistData
	if err := json.Unmarshal(m[1], &data); err != nil {
		return nil, err
	}
	return &data, nil
}

func fetchActiveUsers(domain string) int {
	proto := "https://"
	if strings.Contains(domain, "localhost") {
		proto = "http://"
	}
	resp, err := http.Get(proto + domain + "/api/public/active-users")
	if err != nil {
		return 0
	}
	defer resp.Body.Close()
	var r struct {
		ActiveUsers int `json:"active_users"`
	}
	json.NewDecoder(resp.Body).Decode(&r)
	return r.ActiveUsers
}

func getCachedArtistData(domain string) (*ArtistData, error) {
	cacheMu.RLock()
	d, ok := cache[domain]
	ct := cacheTime[domain]
	cacheMu.RUnlock()

	if ok && time.Since(ct) < 5*time.Minute {
		return d, nil
	}

	d, err := fetchArtistData(domain)
	if err != nil {
		return nil, err
	}

	cacheMu.Lock()
	cache[domain] = d
	cacheTime[domain] = time.Now()
	cacheMu.Unlock()
	return d, nil
}

func main() {
	loadConfig()
	http.HandleFunc("/", indexHandler)
	http.HandleFunc("/api/refresh", refreshHandler)
	http.HandleFunc("/api/playlists", playlistsHandler)
	log.Println("Listening on :9090")
	log.Fatal(http.ListenAndServe(":9090", nil))
}

func indexHandler(w http.ResponseWriter, r *http.Request) {
	cfgMu.RLock()
	artists := cfg.Artists
	cfgMu.RUnlock()

	type ArtistView struct {
		Domain      string
		Name        string
		Data        *ArtistData
		Err         string
		ActiveUsers int
	}

	var views []ArtistView
	for _, a := range artists {
		v := ArtistView{Domain: a.Domain, Name: a.Name}
		d, err := getCachedArtistData(a.Domain)
		if err != nil {
			v.Err = err.Error()
		} else {
			v.Data = d
		}
		v.ActiveUsers = fetchActiveUsers(a.Domain)
		views = append(views, v)
	}

	tmpl := template.Must(template.New("").Funcs(template.FuncMap{
		"imgSrc": func(domain, url string) string {
			if strings.HasPrefix(url, "http") {
				return url
			}
			return "https://" + domain + "/images/" + url
		},
	}).ParseFiles("templates/index.html"))
	tmpl.ExecuteTemplate(w, "index.html", views)
}

func refreshHandler(w http.ResponseWriter, r *http.Request) {
	cacheMu.Lock()
	cache = make(map[string]*ArtistData)
	cacheTime = make(map[string]time.Time)
	cacheMu.Unlock()
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func playlistsHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	switch r.Method {
	case http.MethodGet:
		data, _ := os.ReadFile("playlists.json")
		if len(data) == 0 {
			data = []byte("[]")
		}
		w.Write(data)
	case http.MethodPost:
		var pl Playlist
		if err := json.NewDecoder(r.Body).Decode(&pl); err != nil {
			http.Error(w, "invalid", http.StatusBadRequest)
			return
		}
		var all []Playlist
		existing, _ := os.ReadFile("playlists.json")
		json.Unmarshal(existing, &all)
		all = append(all, pl)
		data, _ := json.MarshalIndent(all, "", "  ")
		os.WriteFile("playlists.json", data, 0644)
		json.NewEncoder(w).Encode(all)
	case http.MethodDelete:
		os.WriteFile("playlists.json", []byte("[]"), 0644)
		w.WriteHeader(http.StatusOK)
	}
}
