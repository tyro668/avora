// Package saas is the mock business service (the role of the missing
// sophorn-mock-server): user login, the "link a device" page where a signed-in
// user types the code shown by the desktop connector, a device list, and a
// chat page whose backend proxies the gateway's OpenAI-compatible stream.
// The tenant API key stays server-side; browsers only hold a session cookie.
package saas

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/tyro668/avora/internal/lmbp"
)

type Config struct {
	PublicURL        string // this service's external origin (used in link_url)
	GatewayURL       string // gateway as reached from this backend
	PublicGatewayURL string // gateway as reached from desktops (defaults to GatewayURL)
	TenantID         string
	TenantAPIKey     string
	Users            map[string]string // user → password (mock only)
}

type Server struct {
	cfg      Config
	mu       sync.Mutex
	sessions map[string]string
	// pins records, per user, the device key thumbprint (jkt) received through
	// the pairing link; it anchors trust in the device's E2EE key.
	pins   map[string]map[string]string
	client *http.Client
}

func New(cfg Config) *Server {
	if cfg.PublicGatewayURL == "" {
		cfg.PublicGatewayURL = cfg.GatewayURL
	}
	return &Server{cfg: cfg, sessions: map[string]string{}, pins: map[string]map[string]string{}, client: &http.Client{}}
}

func (s *Server) Handler() http.Handler {
	m := http.NewServeMux()
	m.HandleFunc(lmbp.DiscoveryPath, s.discovery)
	m.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(`{"status":"ok"}`)) })
	m.HandleFunc("/login", s.login)
	m.HandleFunc("/logout", s.logout)
	m.HandleFunc("/", s.auth(s.home))
	m.HandleFunc("/link", s.auth(s.link))
	m.HandleFunc("/api/devices", s.auth(s.proxy("GET", "/lmbp/v1/tenant/devices")))
	m.HandleFunc("/api/models", s.auth(s.proxy("GET", "/v1/models")))
	m.HandleFunc("/api/chat", s.auth(s.proxy("POST", "/v1/chat/completions")))
	m.HandleFunc("/api/chat/e2ee", s.auth(s.e2eeChat))
	m.HandleFunc("/api/devices/revoke", s.auth(s.revoke))
	return m
}

// discovery is public and contains no secrets and no codes.
func (s *Server) discovery(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]string{
		"gateway_url": s.cfg.PublicGatewayURL,
		"tenant":      s.cfg.TenantID,
		"link_url":    strings.TrimRight(s.cfg.PublicURL, "/") + "/link",
		"protocol":    "lmbp",
	})
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	lang := languageOverride(r)
	ui := forRequest(r)
	next := r.FormValue("next")
	if !strings.HasPrefix(next, "/") || strings.HasPrefix(next, "//") || strings.Contains(next, `\`) {
		next = localizedPath("/", lang)
	}
	data := map[string]string{"Next": next, "Lang": lang}
	if r.Method == http.MethodGet {
		ui.page.ExecuteTemplate(w, "login", data)
		return
	}
	u, p := r.FormValue("user"), r.FormValue("password")
	want, ok := s.cfg.Users[u]
	if !ok || subtle.ConstantTimeCompare([]byte(want), []byte(p)) != 1 {
		w.WriteHeader(401)
		data["Error"] = ui.loginError
		ui.page.ExecuteTemplate(w, "login", data)
		return
	}
	b := make([]byte, 24)
	_, _ = rand.Read(b)
	sid := hex.EncodeToString(b)
	s.mu.Lock()
	s.sessions[sid] = u
	s.mu.Unlock()
	http.SetCookie(w, &http.Cookie{Name: "sid", Value: sid, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode, Expires: time.Now().Add(12 * time.Hour)})
	http.Redirect(w, r, next, http.StatusSeeOther)
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie("sid"); err == nil {
		s.mu.Lock()
		delete(s.sessions, c.Value)
		s.mu.Unlock()
	}
	http.SetCookie(w, &http.Cookie{Name: "sid", Value: "", Path: "/", MaxAge: -1})
	http.Redirect(w, r, localizedPath("/login", languageOverride(r)), http.StatusSeeOther)
}

type userHandler func(w http.ResponseWriter, r *http.Request, user string)

func (s *Server) auth(h userHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		user := ""
		if c, err := r.Cookie("sid"); err == nil {
			s.mu.Lock()
			user = s.sessions[c.Value]
			s.mu.Unlock()
		}
		if user == "" {
			if strings.HasPrefix(r.URL.Path, "/api/") {
				http.Error(w, `{"error":{"message":"login required","code":"UNAUTHENTICATED"}}`, 401)
				return
			}
			query := url.Values{"next": {r.URL.RequestURI()}}
			if lang := languageOverride(r); lang != "" {
				query.Set("lang", lang)
			}
			http.Redirect(w, r, "/login?"+query.Encode(), http.StatusSeeOther)
			return
		}
		// CSRF: SameSite=Strict cookie plus an Origin check on state-changing requests.
		if r.Method != http.MethodGet {
			if o := r.Header.Get("Origin"); o != "" && o != strings.TrimRight(s.cfg.PublicURL, "/") {
				http.Error(w, "cross-origin request rejected", 403)
				return
			}
		}
		h(w, r, user)
	}
}

func (s *Server) gw(r *http.Request, method, path string, body io.Reader, user string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(r.Context(), method, s.cfg.GatewayURL+path, body)
	if err != nil {
		return nil, err
	}
	for _, h := range []string{"Idempotency-Key", "Last-Event-ID"} {
		if v := r.Header.Get(h); v != "" {
			req.Header.Set(h, v)
		}
	}
	req.Header.Set("Authorization", "Bearer "+s.cfg.TenantAPIKey)
	req.Header.Set("X-End-User", user) // identity comes from our session, never from the browser
	req.Header.Set("Content-Type", "application/json")
	return s.client.Do(req)
}

// proxy forwards to the gateway and streams the response through unbuffered.
func (s *Server) proxy(method, path string) userHandler {
	return func(w http.ResponseWriter, r *http.Request, user string) {
		if r.Method != method {
			http.Error(w, "method not allowed", 405)
			return
		}
		var body io.Reader
		if method == http.MethodPost {
			body = http.MaxBytesReader(w, r.Body, 40<<20) // images travel inline as data: URIs
		}
		resp, err := s.gw(r, method, path, body, user)
		if err != nil {
			http.Error(w, `{"error":{"message":"gateway unreachable","code":"DEVICE_OFFLINE"}}`, 502)
			return
		}
		defer resp.Body.Close()
		for _, h := range []string{"Content-Type", "Cache-Control", "X-Task-Id", "Retry-After"} {
			if v := resp.Header.Get(h); v != "" {
				w.Header().Set(h, v)
			}
		}
		w.Header().Set("X-Accel-Buffering", "no")
		w.WriteHeader(resp.StatusCode)
		f, _ := w.(http.Flusher)
		buf := make([]byte, 4096)
		for {
			n, err := resp.Body.Read(buf)
			if n > 0 {
				_, _ = w.Write(buf[:n])
				if f != nil {
					f.Flush()
				}
			}
			if err != nil {
				return
			}
		}
	}
}

func (s *Server) link(w http.ResponseWriter, r *http.Request, user string) {
	data := map[string]any{"Lang": languageOverride(r), "User": user, "Code": r.URL.Query().Get("user_code"), "JKT": r.URL.Query().Get("jkt")}
	if r.Method == http.MethodPost {
		jkt := r.FormValue("jkt")
		b, _ := json.Marshal(map[string]any{"user_code": r.FormValue("user_code"), "deny": r.FormValue("deny") == "1", "jkt": jkt})
		resp, err := s.gw(r, "POST", "/lmbp/v1/tenant/devices/approvals", strings.NewReader(string(b)), user)
		if err != nil {
			data["Error"] = forRequest(r).gatewayError
		} else {
			var out map[string]any
			_ = json.NewDecoder(resp.Body).Decode(&out)
			resp.Body.Close()
			if resp.StatusCode == 200 {
				data["Result"] = out
				if dev, _ := out["device_id"].(string); dev != "" && jkt != "" && out["status"] == "approved" {
					s.mu.Lock()
					if s.pins[user] == nil {
						s.pins[user] = map[string]string{}
					}
					s.pins[user][dev] = jkt // the gateway verified it matches the paired key
					s.mu.Unlock()
				}
			} else {
				data["Error"] = forRequest(r).approvalError
			}
			if wantsJSON(r) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(resp.StatusCode)
				_ = json.NewEncoder(w).Encode(out)
				return
			}
		}
	}
	forRequest(r).page.ExecuteTemplate(w, "link", data)
}

func (s *Server) revoke(w http.ResponseWriter, r *http.Request, user string) {
	id := r.FormValue("device_id")
	if r.Method != http.MethodPost || !strings.HasPrefix(id, "dev_") {
		http.Error(w, "bad request", 400)
		return
	}
	s.proxy("POST", "/lmbp/v1/tenant/devices/"+id+"/revoke")(w, r, user)
}

func (s *Server) home(w http.ResponseWriter, r *http.Request, user string) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	forRequest(r).page.ExecuteTemplate(w, "home", map[string]string{"Lang": languageOverride(r), "User": user, "Tenant": s.cfg.TenantID, "Public": s.cfg.PublicURL})
}

func wantsJSON(r *http.Request) bool {
	return strings.Contains(r.Header.Get("Accept"), "application/json")
}
