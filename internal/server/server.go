package server

import (
	"log"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/dev2k6/command-code-proxy-server/internal/proxy"
)

const defaultPort = "55990"
const defaultHost = "127.0.0.1"

// Server represents the HTTP server
type Server struct {
	Port    string
	Host    string
	Proxy   *proxy.Proxy
	Handler http.Handler
}

// NewServer creates a new server instance
func NewServer(p *proxy.Proxy) *Server {
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/chat/completions", logger(p, p.HandleChatCompletions))
	mux.HandleFunc("/chat/completions", logger(p, p.HandleChatCompletions))
	mux.HandleFunc("/v1/responses", logger(p, p.HandleResponses))
	mux.HandleFunc("/v1/models", logger(p, p.HandleModels))
	mux.HandleFunc("/v1/auth/check", logger(p, p.HandleKeyCheck))
	mux.HandleFunc("/health", logger(p, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(`{"status":"ok"}`))
	}))
	mux.HandleFunc("/opencode-template.jsonc", logger(p, p.HandleOpenCodeTemplate))

	return &Server{
		Port:    defaultPort,
		Host:    defaultHost,
		Proxy:   p,
		Handler: mux,
	}
}

// SetPort sets the port for the server
func (s *Server) SetPort(port string) {
	if port != "" {
		s.Port = port
	}
}

// SetHost sets the host for the server
func (s *Server) SetHost(host string) {
	if host != "" {
		s.Host = host
	}
}

// GetPort returns the server port
func (s *Server) GetPort() string {
	return s.Port
}

// GetHost returns the server host
func (s *Server) GetHost() string {
	return s.Host
}

// statusRecorder captures the response status for logging.
type statusRecorder struct {
	http.ResponseWriter
	status int
	bytes  int
}

func (s *statusRecorder) WriteHeader(code int) {
	s.status = code
	s.ResponseWriter.WriteHeader(code)
}

func (s *statusRecorder) Write(data []byte) (int, error) {
	if s.status == 0 {
		s.status = http.StatusOK
	}
	n, err := s.ResponseWriter.Write(data)
	s.bytes += n
	return n, err
}

func (s *statusRecorder) Flush() {
	if flusher, ok := s.ResponseWriter.(http.Flusher); ok {
		flusher.Flush()
	}
}

// requestIP returns the client IP, preferring the proxy headers.
func requestIP(r *http.Request) string {
	if forwarded := r.Header.Get("X-Forwarded-For"); forwarded != "" {
		return strings.TrimSpace(strings.Split(forwarded, ",")[0])
	}
	if real := r.Header.Get("X-Real-Ip"); real != "" {
		return strings.TrimSpace(real)
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// logger emits exactly one readable summary line per request.
func logger(p *proxy.Proxy, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		info := proxy.NewSummaryInfo()
		r = r.WithContext(proxy.WithSummary(r.Context(), info))
		recorder := &statusRecorder{ResponseWriter: w}
		next(recorder, r)
		if recorder.status == 0 {
			recorder.status = http.StatusOK
		}
		if p.LogRequests {
			proxy.LogSummary(proxy.Summary{
				Started: start,
				Method:  r.Method,
				Path:    r.URL.Path,
				Status:  recorder.status,
				IP:      requestIP(r),
				Info:    info,
			})
		}
	}
}

// Start starts the HTTP server
func (s *Server) Start() {
	addr := s.Host + ":" + s.Port
	if err := http.ListenAndServe(addr, s.Handler); err != nil {
		log.Fatalf("Server failed: %v", err)
	}
}
