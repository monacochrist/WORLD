package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"html/template"
	"io"
	"log"
	"net/http"
	"net/smtp"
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
	TokenBalance int      `json:"token_balance"`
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

type SSOToken struct {
	Email   string    `json:"email"`
	Expires time.Time `json:"expires"`
}

type MagicLinkToken struct {
	Email   string `json:"email"`
	Expires int64  `json:"expires"`
}

var (
	cfg          Config
	cfgMu        sync.RWMutex
	cache        = make(map[string]*ArtistData)
	cacheMu      sync.RWMutex
	cacheTime    = make(map[string]time.Time)
	ssoTokens    = make(map[string]SSOToken)
	ssoTokenMu   sync.Mutex
	magicMu      sync.Mutex
	magicPath    = "magic_tokens.json"
	smtpHost     = os.Getenv("SMTP_HOST")
	smtpPort     = os.Getenv("SMTP_PORT")
	smtpUser     = os.Getenv("SMTP_USER")
	smtpPass     = os.Getenv("SMTP_PASS")
	smtpFrom     = os.Getenv("SMTP_FROM")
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

func loadMagicTokens() (map[string]MagicLinkToken, error) {
	data, err := os.ReadFile(magicPath)
	if err != nil {
		if os.IsNotExist(err) {
			return make(map[string]MagicLinkToken), nil
		}
		return nil, err
	}
	tokens := make(map[string]MagicLinkToken)
	if err := json.Unmarshal(data, &tokens); err != nil {
		return nil, err
	}
	return tokens, nil
}

func saveMagicTokens(tokens map[string]MagicLinkToken) error {
	data, err := json.MarshalIndent(tokens, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(magicPath, data, 0644)
}

func generateToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func generateSSOToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func protocolForDomain(domain string) string {
	if strings.Contains(domain, "localhost") {
		return "http://"
	}
	return "https://"
}

func fetchArtistData(domain string) (*ArtistData, error) {
	proto := protocolForDomain(domain)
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
	proto := protocolForDomain(domain)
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

func fetchTokenSupply(domain string) int {
	proto := protocolForDomain(domain)
	resp, err := http.Get(proto + domain + "/api/public/token-supply")
	if err != nil {
		return 0
	}
	defer resp.Body.Close()
	var r struct {
		TotalSupply int `json:"total_supply"`
	}
	json.NewDecoder(resp.Body).Decode(&r)
	return r.TotalSupply
}

func fetchTotalSeconds(domain string) int {
	proto := protocolForDomain(domain)
	resp, err := http.Get(proto + domain + "/api/public/total-seconds")
	if err != nil {
		return 0
	}
	defer resp.Body.Close()
	var r struct {
		TotalSeconds int `json:"total_seconds"`
	}
	json.NewDecoder(resp.Body).Decode(&r)
	return r.TotalSeconds
}

func fetchStreamCounts(domain string) map[string]int64 {
	proto := protocolForDomain(domain)
	resp, err := http.Get(proto + domain + "/api/public/stream-counts")
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	var r map[string]int64
	json.NewDecoder(resp.Body).Decode(&r)
	return r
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

func sendMagicLinkEmail(email, link string) error {
	if smtpHost == "" {
		return fmt.Errorf("SMTP not configured")
	}
	auth := smtp.PlainAuth("", smtpUser, smtpPass, smtpHost)
	msg := []byte("From: " + smtpFrom + "\r\n" +
		"To: " + email + "\r\n" +
		"Subject: Sign in to World Aggregator\r\n" +
		"Content-Type: text/plain; charset=utf-8\r\n" +
		"\r\n" +
		"Click the link below to sign in:\r\n" +
		"\r\n" +
		link + "\r\n" +
		"\r\n" +
		"This link expires in 15 minutes.\r\n")
	return smtp.SendMail(smtpHost+":"+smtpPort, auth, smtpFrom, []string{email}, msg)
}

func main() {
	loadConfig()

	http.HandleFunc("/", indexHandler)
	http.HandleFunc("/api/refresh", refreshHandler)
	http.HandleFunc("/api/playlists", playlistsHandler)
	http.HandleFunc("/api/sso-login", ssoLoginHandler)
	http.HandleFunc("/api/sso-login-as", ssoLoginAsHandler)
	http.HandleFunc("/api/public/verify-sso", verifySSOHandler)
	http.HandleFunc("/api/send-magic-link", sendMagicLinkHandler)
	http.HandleFunc("/api/verify", verifyMagicLinkHandler)
	http.HandleFunc("/api/propagate", propagateHandler)
	http.HandleFunc("/api/propagation-status", propagationStatusHandler)
	log.Println("Listening on :9090")
	log.Fatal(http.ListenAndServe(":9090", nil))
}

func indexHandler(w http.ResponseWriter, r *http.Request) {
	cfgMu.RLock()
	artists := cfg.Artists
	cfgMu.RUnlock()

	type ArtistView struct {
		Domain        string
		Name          string
		Data          *ArtistData
		Err           string
		ActiveUsers   int
		TokenSupply   int
		TotalSeconds  int
		StreamCounts  map[string]int64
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
		v.TokenSupply = fetchTokenSupply(a.Domain)
		v.TotalSeconds = fetchTotalSeconds(a.Domain)
		v.StreamCounts = fetchStreamCounts(a.Domain)
		views = append(views, v)
	}

	ssoToken := ""
	if c, err := r.Cookie("email"); err == nil {
		t, _ := generateSSOToken()
		ssoToken = t
		ssoTokenMu.Lock()
		ssoTokens[t] = SSOToken{Email: c.Value, Expires: time.Now().Add(5 * time.Minute)}
		ssoTokenMu.Unlock()
	}

	artistsJSON, _ := json.Marshal(artists)
	streamCountsJSON := make(map[string]map[string]int64)
	for _, v := range views {
		streamCountsJSON[v.Domain] = v.StreamCounts
	}
	scJSON, _ := json.Marshal(streamCountsJSON)
	tmpl := template.Must(template.New("").Funcs(template.FuncMap{
		"imgSrc": func(domain, url string) string {
			if strings.HasPrefix(url, "http") {
				return url
			}
			u := protocolForDomain(domain) + domain + "/images/" + url
			if ssoToken != "" {
				u += "?sso_token=" + ssoToken
			}
			return u
		},
		"json": func(v interface{}) string {
			b, _ := json.Marshal(v)
			return string(b)
		},
	}).ParseFiles("templates/index.html"))
	tmpl.ExecuteTemplate(w, "index.html", map[string]interface{}{
		"Artists":       views,
		"ArtistsJSON":   template.JS(artistsJSON),
		"StreamCounts":  template.JS(scJSON),
		"SSOToken":      ssoToken,
	})
}

func refreshHandler(w http.ResponseWriter, r *http.Request) {
	cacheMu.Lock()
	cache = make(map[string]*ArtistData)
	cacheTime = make(map[string]time.Time)
	cacheMu.Unlock()
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func sendMagicLinkHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var body struct {
		Email string `json:"email"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Email == "" || !strings.Contains(body.Email, "@") {
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]string{"error": "valid email required"})
		return
	}
	token, err := generateToken()
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		json.NewEncoder(w).Encode(map[string]string{"error": "server error"})
		return
	}
	magicMu.Lock()
	tokens, err := loadMagicTokens()
	if err != nil {
		magicMu.Unlock()
		w.WriteHeader(http.StatusInternalServerError)
		json.NewEncoder(w).Encode(map[string]string{"error": "server error"})
		return
	}
	tokens[token] = MagicLinkToken{Email: body.Email, Expires: time.Now().Add(15 * time.Minute).Unix()}
	saveMagicTokens(tokens)
	magicMu.Unlock()
	proto := "http://"
	if r.TLS != nil {
		proto = "https://"
	}
	link := proto + r.Host + "/api/verify?token=" + token
	log.Printf("sending magic link to %s: %s", body.Email, link)
	if err := sendMagicLinkEmail(body.Email, link); err != nil {
		log.Printf("email error: %v", err)
		w.WriteHeader(http.StatusInternalServerError)
		json.NewEncoder(w).Encode(map[string]string{"error": "failed to send email"})
		return
	}
	json.NewEncoder(w).Encode(map[string]string{"ok": "check your email"})
}

func verifyMagicLinkHandler(w http.ResponseWriter, r *http.Request) {
	token := r.URL.Query().Get("token")
	if token == "" {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	magicMu.Lock()
	tokens, err := loadMagicTokens()
	magicMu.Unlock()
	if err != nil {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	mt, ok := tokens[token]
	if !ok || time.Now().Unix() > mt.Expires {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	magicMu.Lock()
	delete(tokens, token)
	saveMagicTokens(tokens)
	magicMu.Unlock()

	http.SetCookie(w, &http.Cookie{
		Name:   "email",
		Value:  mt.Email,
		Path:   "/",
		MaxAge: 365 * 24 * 60 * 60,
	})
	http.Redirect(w, r, "/api/propagate", http.StatusSeeOther)
}

var (
	propagations   = make(map[string]map[string]time.Time) // email -> domain -> time
	propMu         sync.Mutex
	propPath       = "propagations.json"
)

func loadPropagations() error {
	data, err := os.ReadFile(propPath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	return json.Unmarshal(data, &propagations)
}

func savePropagations() error {
	data, err := json.MarshalIndent(propagations, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(propPath, data, 0644)
}

func propagationStatusHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	email := r.URL.Query().Get("email")
	if email == "" {
		json.NewEncoder(w).Encode(map[string]interface{}{"propagated": []string{}})
		return
	}
	propMu.Lock()
	loadPropagations()
	domains := propagations[email]
	propMu.Unlock()

	var propagated []string
	for d := range domains {
		if time.Since(domains[d]) < 24*time.Hour {
			propagated = append(propagated, d)
		}
	}
	json.NewEncoder(w).Encode(map[string]interface{}{"propagated": propagated})
}

func propagateHandler(w http.ResponseWriter, r *http.Request) {
	email, err := r.Cookie("email")
	if err != nil {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	cfgMu.RLock()
	artists := cfg.Artists
	cfgMu.RUnlock()

	type PropagateJob struct {
		Name      string
		Domain    string
		URL       string
	}

	var jobs []PropagateJob
	for _, a := range artists {
		token, _ := generateSSOToken()
		ssoTokenMu.Lock()
		ssoTokens[token] = SSOToken{Email: email.Value, Expires: time.Now().Add(5 * time.Minute)}
		ssoTokenMu.Unlock()

		proto := protocolForDomain(a.Domain)
		url := proto + a.Domain + "/sso-login?sso_token=" + token + "&iframe=1"
		jobs = append(jobs, PropagateJob{Name: a.Name, Domain: a.Domain, URL: url})
	}

	// Track propagation server-side
	propMu.Lock()
	loadPropagations()
	if propagations[email.Value] == nil {
		propagations[email.Value] = make(map[string]time.Time)
	}
	for _, a := range artists {
		propagations[email.Value][a.Domain] = time.Now()
	}
	savePropagations()
	propMu.Unlock()

	tmpl := template.Must(template.New("").Funcs(template.FuncMap{
		"count": func() int { return len(jobs) },
	}).ParseFiles("templates/propagate.html"))
	tmpl.ExecuteTemplate(w, "propagate.html", jobs)
}

func ssoLoginHandler(w http.ResponseWriter, r *http.Request) {
	email, err := r.Cookie("email")
	if err != nil {
		http.Error(w, "Not logged in", http.StatusUnauthorized)
		return
	}
	redirect := r.URL.Query().Get("redirect")
	if redirect == "" {
		http.Error(w, "redirect required", http.StatusBadRequest)
		return
	}
	token, err := generateSSOToken()
	if err != nil {
		http.Error(w, "server error", http.StatusInternalServerError)
		return
	}
	ssoTokenMu.Lock()
	ssoTokens[token] = SSOToken{Email: email.Value, Expires: time.Now().Add(5 * time.Minute)}
	ssoTokenMu.Unlock()
	sep := "?"
	if strings.Contains(redirect, "?") {
		sep = "&"
	}
	http.Redirect(w, r, redirect+sep+"sso_token="+token, http.StatusSeeOther)
}

func ssoLoginAsHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var body struct {
		Email  string `json:"email"`
		Domain string `json:"domain"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Email == "" || body.Domain == "" {
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]string{"error": "email and domain required"})
		return
	}
	token, err := generateSSOToken()
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		json.NewEncoder(w).Encode(map[string]string{"error": "server error"})
		return
	}
	ssoTokenMu.Lock()
	ssoTokens[token] = SSOToken{Email: body.Email, Expires: time.Now().Add(5 * time.Minute)}
	ssoTokenMu.Unlock()

	proto := protocolForDomain(body.Domain)
	url := proto + body.Domain + "/sso-login?sso_token=" + token + "&iframe=1"
	json.NewEncoder(w).Encode(map[string]string{"url": url})
}

func verifySSOHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	token := r.URL.Query().Get("token")
	if token == "" {
		json.NewEncoder(w).Encode(map[string]bool{"valid": false})
		return
	}
	ssoTokenMu.Lock()
	t, ok := ssoTokens[token]
	ssoTokenMu.Unlock()
	if !ok || time.Now().After(t.Expires) {
		json.NewEncoder(w).Encode(map[string]bool{"valid": false})
		return
	}
	json.NewEncoder(w).Encode(map[string]interface{}{"valid": true, "email": t.Email})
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
